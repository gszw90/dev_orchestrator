package enum

// LLMStatus is the outcome of an LLM call.
type LLMStatus string

const (
	LLMOK            LLMStatus = "ok"
	LLMError         LLMStatus = "error"
	LLMInvalidOutput LLMStatus = "invalid_output"
)

// LLMProtocol is the wire protocol of an LLM provider; each one has an adapter.
type LLMProtocol string

const (
	ProtocolOpenAI    LLMProtocol = "openai"
	ProtocolAnthropic LLMProtocol = "anthropic"
)
