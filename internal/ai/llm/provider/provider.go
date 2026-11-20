// Package provider defines the protocol-neutral contract every LLM adapter implements.
// Adapters live in subpackages; llm picks one per configured protocol.
package provider

import "context"

// Provider sends one prompt to a model service.
type Provider interface {
	Send(ctx context.Context, req Request) (Response, error)
}

// Request is a protocol-neutral prompt; the reply must be a JSON object.
type Request struct {
	System string
	User   string
}

// Response is the model's text and token usage.
type Response struct {
	Text         string
	InputTokens  *int
	OutputTokens *int
}
