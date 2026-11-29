// Package agent 对外暴露可运行的 Agent Loop 与工具注册表。
// 实现位于 internal/agent，本包通过类型别名保持公开 API 稳定。
package agent

import (
	"context"
	"encoding/json"

	core "github.com/zhangjing2018zj/agent-control-plane-go/internal/agent"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/llm"
)

type Tool = core.Tool
type Registry = core.Registry
type Request = core.Request
type Result = core.Result
type ToolExecution = core.ToolExecution
type Runner = core.Runner
type StreamEvent = core.StreamEvent
type StreamSink = core.StreamSink

var ErrMaxSteps = core.ErrMaxSteps
var NewRegistry = core.NewRegistry

// NewRunner 构造公开 Agent Runner。
func NewRunner(client llm.ChatClient, tools *Registry, defaultModel string, maxSteps int) *Runner {
	return core.NewRunner(client, tools, defaultModel, maxSteps)
}

// ToolFunc 用函数字面量快速实现 Tool，便于示例与测试。
type ToolFunc struct {
	ToolDefinition llm.ToolDefinition
	Run            func(context.Context, json.RawMessage) (string, error)
}

func (f ToolFunc) Definition() llm.ToolDefinition {
	return f.ToolDefinition
}

func (f ToolFunc) Execute(ctx context.Context, input json.RawMessage) (string, error) {
	return f.Run(ctx, input)
}
