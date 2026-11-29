// Package agent 实现可自由输入任务的 Agent Loop：多轮模型调用 + 工具执行，
// 支持同步结果与 SSE 流式事件。与 controlplane 的场景跑批相互独立。
package agent

import (
	"context"
	"encoding/json"

	"github.com/zhangjing2018zj/agent-control-plane-go/internal/llm"
)

// Tool 是 Agent 可调用的本地工具：声明 schema，并按 JSON 参数执行。
type Tool interface {
	Definition() llm.ToolDefinition
	Execute(context.Context, json.RawMessage) (string, error)
}

// ToolExecution 记录单次工具调用的入参、结果与耗时。
type ToolExecution struct {
	CallID     string `json:"call_id"`
	Name       string `json:"name"`
	Arguments  string `json:"arguments"`
	Result     string `json:"result"`
	Error      string `json:"error,omitempty"`
	DurationMS int    `json:"duration_ms"`
}

// Request 是一次自由对话的输入；History 仅接受 user/assistant 角色。
type Request struct {
	Message string
	History []llm.Message
	Model   string
}

// Result 汇总最终回答、步数、工具轨迹与 token 用量。
type Result struct {
	Answer       string          `json:"answer"`
	Model        string          `json:"model"`
	Steps        int             `json:"steps"`
	ToolCalls    []ToolExecution `json:"tool_calls"`
	InputTokens  int             `json:"input_tokens"`
	OutputTokens int             `json:"output_tokens"`
}

// StreamEvent 是流式推送的增量事件（token / 工具过程 / 完成）。
type StreamEvent struct {
	Type      string     `json:"type"`
	Step      int        `json:"step,omitempty"`
	Model     string     `json:"model,omitempty"`
	Delta     string     `json:"delta,omitempty"`
	Tool      string     `json:"tool,omitempty"`
	Arguments string     `json:"arguments,omitempty"`
	Result    string     `json:"result,omitempty"`
	Error     string     `json:"error,omitempty"`
	Usage     *llm.Usage `json:"usage,omitempty"`
	Answer    string     `json:"answer,omitempty"`
}

// StreamSink 消费流式事件；返回 error 可中断执行。
type StreamSink func(context.Context, StreamEvent) error
