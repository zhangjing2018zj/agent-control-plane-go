// Package llm 对外暴露控制面使用的稳定 Chat / Tool Calling 协议。
// 实现位于 internal/llm，本包通过类型别名保持公开 API 稳定。
package llm

import core "github.com/zhangjing2018zj/agent-control-plane-go/internal/llm"

type ChatClient = core.ChatClient
type StreamingChatClient = core.StreamingChatClient
type ChatRequest = core.ChatRequest
type ChatResponse = core.ChatResponse
type ChatDelta = core.ChatDelta
type Message = core.Message
type ToolCall = core.ToolCall
type ToolCallDelta = core.ToolCallDelta
type FunctionCall = core.FunctionCall
type ToolDefinition = core.ToolDefinition
type ToolFunction = core.ToolFunction
type Usage = core.Usage
type MultiClient = core.MultiClient

var NewMultiClient = core.NewMultiClient
