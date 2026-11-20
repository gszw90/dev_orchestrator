// Package openai adapts OpenAI-compatible services (OpenAI, DeepSeek, Ollama, ...) to provider.Provider.
package openai

import (
	"context"
	"errors"
	"time"

	sdk "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/shared"

	"dev_orchestrator/internal/ai/llm/provider"
	"dev_orchestrator/internal/config"
)

// Adapter calls the Chat Completions API in JSON mode.
type Adapter struct {
	client sdk.Client
	model  string
}

// New builds an adapter; SDK retries are off because llm.Client owns retries.
func New(p config.Provider, timeout time.Duration) *Adapter {
	// Explicit base URL and key override OPENAI_* env defaults the SDK would otherwise pick up.
	return &Adapter{model: p.Model, client: sdk.NewClient(option.WithBaseURL(p.BaseURL),
		option.WithAPIKey(p.APIKey), option.WithMaxRetries(0), option.WithRequestTimeout(timeout))}
}

func (a *Adapter) Send(ctx context.Context, req provider.Request) (provider.Response, error) {
	resp, err := a.client.Chat.Completions.New(ctx, sdk.ChatCompletionNewParams{
		Model:          a.model,
		Messages:       []sdk.ChatCompletionMessageParamUnion{sdk.SystemMessage(req.System), sdk.UserMessage(req.User)},
		ResponseFormat: sdk.ChatCompletionNewParamsResponseFormatUnion{OfJSONObject: &shared.ResponseFormatJSONObjectParam{}},
	})
	if err != nil {
		return provider.Response{}, err
	}
	if len(resp.Choices) == 0 {
		return provider.Response{}, errors.New("openai: empty choices")
	}
	return provider.Response{Text: resp.Choices[0].Message.Content,
		InputTokens: new(int(resp.Usage.PromptTokens)), OutputTokens: new(int(resp.Usage.CompletionTokens))}, nil
}
