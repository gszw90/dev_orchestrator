package enum

// LLMStatus is the outcome of an LLM call.
type LLMStatus string

const (
	LLMOK            LLMStatus = "ok"
	LLMError         LLMStatus = "error"
	LLMInvalidOutput LLMStatus = "invalid_output"
)
