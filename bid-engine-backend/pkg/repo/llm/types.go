package llm

import "encoding/json"

type MessageRole string

const (
	RoleSystem MessageRole = "system"
	RoleUser   MessageRole = "user"
	RoleAssist MessageRole = "assistant"
)

type Message struct {
	Role    MessageRole `json:"role"`
	Content string      `json:"content"`
}

const (
	// ThinkingDefault 使用模型默认思考行为（复杂推理/精准抽取/终审等高风险任务）。
	ThinkingDefault = ""
	// ThinkingOff 关闭或最小化隐藏思考（摘要、解读、分级、批量抽取、初判等常规任务，显著降低延迟）。
	ThinkingOff = "off"
	// ThinkingLow 轻量思考档位。
	ThinkingLow = "low"
)

type ChatRequest struct {
	System         string
	Prompt         string
	Messages       []Message
	Model          string
	Temperature    *float64
	TopP           *float64
	MaxTokens      *int
	ResponseFormat any
	ThinkingMode   string
	Extra          map[string]any
}

type ChatResult struct {
	Provider     Provider
	Model        string
	Content      string
	FinishReason string
	Usage        *Usage
	Raw          json.RawMessage
}

type StreamDelta struct {
	Provider     Provider
	Model        string
	ContentDelta string
	FinishReason string
	Usage        *Usage
	Raw          json.RawMessage
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}
