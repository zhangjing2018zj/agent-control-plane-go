package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/zhangjing2018zj/agent-control-plane-go/internal/llm"
)

// maxToolResultBytes 限制单次工具输出大小，避免撑爆后续模型上下文。
const maxToolResultBytes = 24 << 10

// Registry 按工具名索引可调用工具，并向模型暴露统一 function schema。
type Registry struct {
	tools map[string]Tool
}

// NewRegistry 注册一组工具；同名后写覆盖前写。
func NewRegistry(tools ...Tool) *Registry {
	registry := &Registry{tools: make(map[string]Tool, len(tools))}
	for _, tool := range tools {
		definition := tool.Definition()
		registry.tools[definition.Function.Name] = tool
	}
	return registry
}

// Definitions 返回按名称排序的工具 schema。
func (r *Registry) Definitions() []llm.ToolDefinition {
	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	definitions := make([]llm.ToolDefinition, 0, len(names))
	for _, name := range names {
		definitions = append(definitions, r.tools[name].Definition())
	}
	return definitions
}

// Execute 查找并执行工具；未知工具或非法参数写成 error 结果回传，不中断整轮。
func (r *Registry) Execute(ctx context.Context, call llm.ToolCall) ToolExecution {
	started := time.Now()
	execution := ToolExecution{
		CallID:    call.ID,
		Name:      call.Function.Name,
		Arguments: call.Function.Arguments,
	}
	tool, ok := r.tools[call.Function.Name]
	if !ok {
		execution.Error = fmt.Sprintf("unknown tool %q", call.Function.Name)
		execution.Result = `{"error":"unknown tool"}`
		execution.DurationMS = int(time.Since(started).Milliseconds())
		return execution
	}
	arguments := json.RawMessage(call.Function.Arguments)
	if len(arguments) == 0 || !json.Valid(arguments) {
		execution.Error = "tool arguments must be valid JSON"
		execution.Result = `{"error":"invalid tool arguments"}`
		execution.DurationMS = int(time.Since(started).Milliseconds())
		return execution
	}
	result, err := tool.Execute(ctx, arguments)
	if err != nil {
		execution.Error = err.Error()
		result = fmt.Sprintf(`{"error":%q}`, err.Error())
	}
	if len(result) > maxToolResultBytes {
		result = result[:maxToolResultBytes] + "\n[result truncated]"
	}
	execution.Result = result
	execution.DurationMS = int(time.Since(started).Milliseconds())
	return execution
}
