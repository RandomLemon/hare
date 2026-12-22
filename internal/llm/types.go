package llm

import "encoding/json"

// ToolCall is a tool invocation requested by the model. Args is raw JSON text.
type ToolCall struct {
	ID   string
	Name string
	Args string
}

// ToolDef describes a tool exposed to the model.
type ToolDef struct {
	Name        string
	Description string
	Parameters  json.RawMessage // JSON Schema object
}

// Message is a chat completion message.
type Message struct {
	Role       string // "system" | "user" | "assistant" | "tool"
	Content    string
	ToolCalls  []ToolCall // assistant
	ToolCallID string     // tool
}

// Usage reports token usage for a completion.
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}

// Event is an incremental stream event.
type Event struct {
	TextDelta      string
	ReasoningDelta string
	Usage          *Usage
}

// Completion is the assembled result of a streamed chat completion.
type Completion struct {
	Text         string
	Reasoning    string
	ToolCalls    []ToolCall
	Usage        *Usage
	FinishReason string
}
