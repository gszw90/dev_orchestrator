package dto

import "dev_orchestrator/internal/enum"

// LLMRequest records one LLM call.
type LLMRequest struct {
	TaskID       int
	Purpose      string
	Provider     string
	Model        string
	InputTokens  *int
	OutputTokens *int
	LatencyMs    int64
	Status       enum.LLMStatus
	Error        string
}
