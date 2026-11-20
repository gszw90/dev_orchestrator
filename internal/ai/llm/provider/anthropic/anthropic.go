// Package anthropic adapts the Anthropic Messages API to provider.Provider.
package anthropic

import (
	"context"
	"errors"
	"time"

	sdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"dev_orchestrator/internal/ai/llm/provider"
	"dev_orchestrator/internal/config"
)

// Adapter calls the Messages API.
type Adapter struct {
	client sdk.Client
	model  string
}

// New builds an adapter; SDK retries are off because llm.Client owns retries.
func New(p config.Provider, timeout time.Duration) *Adapter {
	return &Adapter{model: p.Model, client: sdk.NewClient(option.WithoutEnvironmentDefaults(),
		option.WithBaseURL(p.BaseURL), option.WithAPIKey(p.APIKey), option.WithMaxRetries(0), option.WithRequestTimeout(timeout))}
}

func (a *Adapter) Send(ctx context.Context, req provider.Request) (provider.Response, error) {
	resp, err := a.client.Messages.New(ctx, sdk.MessageNewParams{
		Model:     sdk.Model(a.model),
		MaxTokens: 8192,
		System:    []sdk.TextBlockParam{{Text: req.System}},
		Messages:  []sdk.MessageParam{sdk.NewUserMessage(sdk.NewTextBlock(req.User))},
	})
	if err != nil {
		return provider.Response{}, err
	}
	for _, b := range resp.Content {
		if b.Type == "text" {
			return provider.Response{Text: b.Text,
				InputTokens: new(int(resp.Usage.InputTokens)), OutputTokens: new(int(resp.Usage.OutputTokens))}, nil
		}
	}
	return provider.Response{}, errors.New("anthropic: no text content")
}
