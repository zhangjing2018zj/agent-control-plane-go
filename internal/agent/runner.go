package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/zhangjing2018zj/agent-control-plane-go/internal/llm"
)

// ErrMaxSteps 表示模型在达到最大步数前仍未给出最终答案。
var ErrMaxSteps = errors.New("agent exceeded maximum steps")

// Runner 驱动「模型建议 → 工具执行 → 回填结果」循环，可选流式推送。
type Runner struct {
	client       llm.ChatClient
	tools        *Registry
	defaultModel string
	maxSteps     int
}

// NewRunner 组装 Runner；maxSteps<=0 时默认 6。
func NewRunner(client llm.ChatClient, tools *Registry, defaultModel string, maxSteps int) *Runner {
	if tools == nil {
		tools = NewRegistry()
	}
	if maxSteps <= 0 {
		maxSteps = 6
	}
	return &Runner{
		client:       client,
		tools:        tools,
		defaultModel: defaultModel,
		maxSteps:     maxSteps,
	}
}

// Run 同步执行 Agent 对话，返回完整 Result。
func (r *Runner) Run(ctx context.Context, request Request) (Result, error) {
	return r.run(ctx, request, nil)
}

// RunStream 与 Run 相同，但通过 sink 推送 token/工具事件。
func (r *Runner) RunStream(ctx context.Context, request Request, sink StreamSink) (Result, error) {
	if sink == nil {
		return Result{}, errors.New("stream sink is required")
	}
	return r.run(ctx, request, sink)
}

// run 是共享实现：sink 非 nil 时优先走 StreamingChatClient。
func (r *Runner) run(ctx context.Context, request Request, sink StreamSink) (Result, error) {
	if strings.TrimSpace(request.Message) == "" {
		return Result{}, errors.New("message is required")
	}
	model := strings.TrimSpace(request.Model)
	if model == "" {
		model = r.defaultModel
	}
	if model == "" {
		return Result{}, errors.New("model is required")
	}

	messages := make([]llm.Message, 0, len(request.History)+2)
	messages = append(messages, llm.Message{
		Role: "system",
		Content: "你是 AgentGuide 知识库与 Agent 工程助手。回答要具体、可执行。 " +
			"当问题涉及 AgentGuide 项目、Agent 架构、RAG、评测、安全或求职资料时，" +
			"必须先调用 search_agentguide 检索；必要时调用 read_document 阅读原文。 " +
			"引用资料时使用 [相对路径] 标注来源。不要声称访问了未提供的网络或系统。",
	})
	for _, message := range request.History {
		if message.Role != "user" && message.Role != "assistant" {
			continue
		}
		if strings.TrimSpace(message.Content) == "" {
			continue
		}
		messages = append(messages, llm.Message{Role: message.Role, Content: message.Content})
	}
	messages = append(messages, llm.Message{Role: "user", Content: request.Message})

	result := Result{
		Model:     model,
		ToolCalls: make([]ToolExecution, 0),
	}
	definitions := r.tools.Definitions()

	for step := 1; step <= r.maxSteps; step++ {
		if err := emit(ctx, sink, StreamEvent{
			Type:  "model_start",
			Step:  step,
			Model: model,
		}); err != nil {
			return Result{}, err
		}
		response, err := r.chat(ctx, llm.ChatRequest{
			Model:     model,
			Messages:  messages,
			Tools:     definitions,
			MaxTokens: 2048,
		}, step, sink)
		if err != nil {
			return Result{}, err
		}
		result.Steps = step
		if response.Model != "" {
			result.Model = response.Model
		}
		result.InputTokens += response.Usage.PromptTokens
		result.OutputTokens += response.Usage.CompletionTokens
		if err := emit(ctx, sink, StreamEvent{
			Type:  "step_usage",
			Step:  step,
			Model: result.Model,
			Usage: &response.Usage,
		}); err != nil {
			return Result{}, err
		}

		if len(response.Message.ToolCalls) == 0 {
			answer := strings.TrimSpace(response.Message.Content)
			if answer == "" {
				return Result{}, errors.New("model returned no final answer")
			}
			result.Answer = answer
			if err := emit(ctx, sink, StreamEvent{
				Type:   "done",
				Step:   step,
				Model:  result.Model,
				Answer: answer,
			}); err != nil {
				return Result{}, err
			}
			return result, nil
		}

		messages = append(messages, llm.Message{
			Role:      "assistant",
			Content:   response.Message.Content,
			ToolCalls: response.Message.ToolCalls,
		})
		for _, call := range response.Message.ToolCalls {
			if err := emit(ctx, sink, StreamEvent{
				Type:      "tool_start",
				Step:      step,
				Tool:      call.Function.Name,
				Arguments: call.Function.Arguments,
			}); err != nil {
				return Result{}, err
			}
			execution := r.tools.Execute(ctx, call)
			result.ToolCalls = append(result.ToolCalls, execution)
			if err := emit(ctx, sink, StreamEvent{
				Type:      "tool_result",
				Step:      step,
				Tool:      execution.Name,
				Arguments: execution.Arguments,
				Result:    execution.Result,
				Error:     execution.Error,
			}); err != nil {
				return Result{}, err
			}
			messages = append(messages, llm.Message{
				Role:       "tool",
				ToolCallID: call.ID,
				Content:    execution.Result,
			})
		}
	}
	return Result{}, fmt.Errorf("%w: limit=%d", ErrMaxSteps, r.maxSteps)
}

func (r *Runner) chat(
	ctx context.Context,
	request llm.ChatRequest,
	step int,
	sink StreamSink,
) (llm.ChatResponse, error) {
	if sink == nil {
		return r.client.Chat(ctx, request)
	}
	streaming, ok := r.client.(llm.StreamingChatClient)
	if !ok {
		response, err := r.client.Chat(ctx, request)
		if err != nil {
			return llm.ChatResponse{}, err
		}
		if response.Message.Content != "" {
			if err := emit(ctx, sink, StreamEvent{
				Type:  "assistant_delta",
				Step:  step,
				Model: response.Model,
				Delta: response.Message.Content,
			}); err != nil {
				return llm.ChatResponse{}, err
			}
		}
		return response, nil
	}
	return streaming.ChatStream(ctx, request, func(delta llm.ChatDelta) error {
		if delta.ReasoningContent != "" {
			if err := emit(ctx, sink, StreamEvent{
				Type:  "reasoning_delta",
				Step:  step,
				Delta: delta.ReasoningContent,
			}); err != nil {
				return err
			}
		}
		if delta.Content != "" {
			if err := emit(ctx, sink, StreamEvent{
				Type:  "assistant_delta",
				Step:  step,
				Delta: delta.Content,
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

func emit(ctx context.Context, sink StreamSink, event StreamEvent) error {
	if sink == nil {
		return nil
	}
	return sink(ctx, event)
}
