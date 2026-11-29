// Package llm 定义与供应商无关的 Chat / Tool Calling / 流式协议类型。
// 业务与 Agent 只依赖本包接口，不绑定具体厂商 SDK。
package llm

import "context"

// ChatClient 是对话补全的最小抽象。
type ChatClient interface {
	Chat(context.Context, ChatRequest) (ChatResponse, error)
}

// StreamingChatClient 在 Chat 基础上支持 token 级流式回调。
type StreamingChatClient interface {
	ChatStream(context.Context, ChatRequest, func(ChatDelta) error) (ChatResponse, error)
}

// ChatRequest 描述一次对话请求，字段对齐 OpenAI-compatible 协议。
type ChatRequest struct {
	Model      string           `json:"model"`
	Messages   []Message        `json:"messages"`
	Tools      []ToolDefinition `json:"tools,omitempty"`
	ToolChoice any              `json:"tool_choice,omitempty"`
	MaxTokens  int              `json:"max_tokens,omitempty"`
}

// Message 支持普通文本、推理内容与工具调用链路。
type Message struct {
	Role             string     `json:"role"`
	Content          string     `json:"content,omitempty"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
}

type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type ToolDefinition struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

type ToolFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// ChatResponse 是规范化后的完整补全结果。
type ChatResponse struct {
	ID           string
	Model        string
	Message      Message
	FinishReason string
	Usage        Usage
	LatencyMS    int
}

// ChatDelta 是流式过程中的一次增量（文本或工具调用片段）。
type ChatDelta struct {
	Content          string          `json:"content,omitempty"`
	ReasoningContent string          `json:"reasoning_content,omitempty"`
	ToolCalls        []ToolCallDelta `json:"tool_calls,omitempty"`
	FinishReason     string          `json:"finish_reason,omitempty"`
	Usage            *Usage          `json:"usage,omitempty"`
}

// ToolCallDelta 是流式返回中尚未拼完整的工具调用片段。
type ToolCallDelta struct {
	Index    int          `json:"index"`
	ID       string       `json:"id,omitempty"`
	Type     string       `json:"type,omitempty"`
	Function FunctionCall `json:"function"`
}
