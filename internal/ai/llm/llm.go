// Package llm calls the internal analysis model over OpenAI-compatible or Anthropic protocols.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"dev_orchestrator/internal/config"
	"dev_orchestrator/internal/enum"
)

// Call is one recorded request, written to llm_requests by the caller.
type Call struct {
	Provider     string
	Model        string
	InputTokens  *int
	OutputTokens *int
	Latency      time.Duration
	Status       enum.LLMStatus
	Err          string
}

// Client sends prompts to the configured provider, then the fallback.
type Client struct {
	cfg     config.LLM
	http    *http.Client
	backoff time.Duration
}

func New(cfg config.LLM) *Client {
	return &Client{cfg: cfg, http: &http.Client{Timeout: cfg.Timeout}, backoff: 2 * time.Second}
}

// Complete asks for JSON; parse rejects bad output, which counts as a failed attempt.
// record receives every attempt so the caller can audit it.
func (c *Client) Complete(ctx context.Context, system, user string, parse func([]byte) error, record func(Call)) error {
	var lastErr error
	for _, name := range []string{c.cfg.Use, c.cfg.Fallback} {
		if name == "" {
			continue
		}
		for attempt := range c.cfg.MaxRetries + 1 {
			if attempt > 0 {
				time.Sleep(c.backoff * time.Duration(attempt))
			}
			if lastErr = c.try(ctx, name, system, user, parse, record); lastErr == nil {
				return nil
			}
		}
	}
	return fmt.Errorf("llm: all providers failed: %w", lastErr)
}

func (c *Client) try(ctx context.Context, name, system, user string, parse func([]byte) error, record func(Call)) error {
	p := c.cfg.Providers[name]
	call := Call{Provider: name, Model: p.Model, Status: enum.LLMOK}
	start := time.Now()
	text, err := c.send(ctx, p, system, user, &call)
	if err == nil {
		if err = parse([]byte(stripFence(text))); err != nil {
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
	return err
}

type usage struct {
	PromptTokens     *int `json:"prompt_tokens"`
	CompletionTokens *int `json:"completion_tokens"`
	InputTokens      *int `json:"input_tokens"`
	OutputTokens     *int `json:"output_tokens"`
}

func (c *Client) send(ctx context.Context, p config.Provider, system, user string, call *Call) (string, error) {
	var resp struct {
		Choices []struct {
			Message struct{ Content string } `json:"message"`
		} `json:"choices"`
		Content []struct{ Text string } `json:"content"`
		Usage   usage                   `json:"usage"`
	}
	if p.Protocol == "anthropic" {
		body := map[string]any{"model": p.Model, "max_tokens": 8192, "system": system,
			"messages": []any{map[string]string{"role": "user", "content": user}}}
		header := http.Header{"x-api-key": {p.APIKey}, "anthropic-version": {"2023-06-01"}}
		if err := c.post(ctx, p.BaseURL+"/v1/messages", header, body, &resp); err != nil {
			return "", err
		}
		call.InputTokens, call.OutputTokens = resp.Usage.InputTokens, resp.Usage.OutputTokens
		if len(resp.Content) == 0 {
			return "", fmt.Errorf("anthropic: empty content")
		}
		return resp.Content[0].Text, nil
	}
	body := map[string]any{"model": p.Model, "response_format": map[string]string{"type": "json_object"},
		"messages": []any{map[string]string{"role": "system", "content": system}, map[string]string{"role": "user", "content": user}}}
	header := http.Header{}
	if p.APIKey != "" {
		header.Set("Authorization", "Bearer "+p.APIKey)
	}
	if err := c.post(ctx, p.BaseURL+"/chat/completions", header, body, &resp); err != nil {
		return "", err
	}
	call.InputTokens, call.OutputTokens = resp.Usage.PromptTokens, resp.Usage.CompletionTokens
	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("openai: empty choices")
	}
	return resp.Choices[0].Message.Content, nil
}

func (c *Client) post(ctx context.Context, url string, header http.Header, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header = header
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("post %s: %w", url, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("post %s: status %d: %.300s", url, resp.StatusCode, data)
	}
	return json.Unmarshal(data, out)
}

func stripFence(s string) string {
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(s, "```"); ok {
		_, rest, _ = strings.Cut(rest, "\n")
		s = strings.TrimSuffix(strings.TrimSpace(rest), "```")
	}
	return strings.TrimSpace(s)
}
