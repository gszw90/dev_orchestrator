// Package llm calls the internal analysis model through the provider adapters,
// adding retries, fallback and per-attempt records on top.
package llm

import (
	"context"
	"fmt"
	"strings"
	"time"

	"dev_orchestrator/internal/ai/llm/provider"
	"dev_orchestrator/internal/ai/llm/provider/anthropic"
	"dev_orchestrator/internal/ai/llm/provider/openai"
	"dev_orchestrator/internal/config"
	"dev_orchestrator/internal/enum"
)

// Call is one recorded request, written to llm_requests by the caller.
type Call struct {
	Provider     string
	Model        string
	InputTokens  int
	OutputTokens int
	Latency      time.Duration
	Status       enum.LLMStatus
	Err          string
}

// newProvider picks the adapter for p.Protocol; a new protocol is one subpackage plus one case here.
func newProvider(p config.Provider, timeout time.Duration) (provider.Provider, error) {
	switch p.Protocol {
	case enum.ProtocolOpenAI:
		return openai.New(p, timeout), nil
	case enum.ProtocolAnthropic:
		return anthropic.New(p, timeout), nil
	}
	return nil, fmt.Errorf("llm protocol %q not supported", p.Protocol)
}

// retryHint is appended to the user prompt after output failed parse.
const retryHint = "\n\n上一次输出未通过校验：%v\n请修正后只输出符合要求的 JSON。"

// Client sends prompts to the configured provider, then the fallback.
type Client struct {
	cfg       config.LLM
	providers map[string]provider.Provider
	backoff   time.Duration
}

// New builds an adapter for every configured provider.
func New(cfg config.LLM) (*Client, error) {
	providers := map[string]provider.Provider{}
	for name, p := range cfg.Providers {
		prov, err := newProvider(p, cfg.Timeout)
		if err != nil {
			return nil, fmt.Errorf("llm provider %s: %w", name, err)
		}
		providers[name] = prov
	}
	return &Client{cfg: cfg, providers: providers, backoff: 2 * time.Second}, nil
}

// Complete asks for JSON; parse rejects bad output, which counts as a failed attempt.
// record receives every attempt so the caller can audit it.
func (c *Client) Complete(ctx context.Context, system, user string, parse func([]byte) error, record func(Call)) error {
	var lastErr error
	prompt := user
	for _, name := range []string{c.cfg.Use, c.cfg.Fallback} {
		if name == "" {
			continue
		}
		for attempt := range c.cfg.MaxRetries + 1 {
			if attempt > 0 {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(c.backoff * time.Duration(attempt)):
				}
			}
			status, err := c.try(ctx, name, system, prompt, parse, record)
			if err == nil {
				return nil
			}
			if lastErr = err; status == enum.LLMInvalidOutput {
				prompt = user + fmt.Sprintf(retryHint, err) // the same prompt tends to get the same wrong answer
			}
		}
	}
	return fmt.Errorf("llm: all providers failed: %w", lastErr)
}

func (c *Client) try(ctx context.Context, name, system, user string, parse func([]byte) error, record func(Call)) (enum.LLMStatus, error) {
	call := Call{Provider: name, Model: c.cfg.Providers[name].Model, Status: enum.LLMOK}
	start := time.Now()
	resp, err := c.providers[name].Send(ctx, provider.Request{System: system, User: user})
	call.InputTokens, call.OutputTokens = resp.InputTokens, resp.OutputTokens
	if err == nil {
		if err = parse([]byte(stripFence(resp.Text))); err != nil {
			call.Status = enum.LLMInvalidOutput
		}
	} else {
		call.Status = enum.LLMError
	}
	if err != nil {
		call.Err = err.Error()
	}
	call.Latency = time.Since(start)
	record(call)
	return call.Status, err
}

func stripFence(s string) string {
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(s, "```"); ok {
		_, rest, _ = strings.Cut(rest, "\n")
		s = strings.TrimSuffix(strings.TrimSpace(rest), "```")
	}
	return strings.TrimSpace(s)
}
