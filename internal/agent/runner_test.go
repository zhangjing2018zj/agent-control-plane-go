package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/zhangjing2018zj/agent-control-plane-go/internal/llm"
)

type scriptedClient struct {
	responses []llm.ChatResponse
	requests  []llm.ChatRequest
}

type streamingClient struct {
	response llm.ChatResponse
	deltas   []llm.ChatDelta
}

func (c streamingClient) Chat(context.Context, llm.ChatRequest) (llm.ChatResponse, error) {
	return c.response, nil
}

func (c streamingClient) ChatStream(
	ctx context.Context,
	_ llm.ChatRequest,
	onDelta func(llm.ChatDelta) error,
) (llm.ChatResponse, error) {
	for _, delta := range c.deltas {
		if err := ctx.Err(); err != nil {
			return llm.ChatResponse{}, err
		}
		if err := onDelta(delta); err != nil {
			return llm.ChatResponse{}, err
		}
	}
	return c.response, nil
}

func (c *scriptedClient) Chat(_ context.Context, request llm.ChatRequest) (llm.ChatResponse, error) {
	c.requests = append(c.requests, request)
	if len(c.responses) == 0 {
		return llm.ChatResponse{}, errors.New("no scripted response")
	}
	response := c.responses[0]
	c.responses = c.responses[1:]
	return response, nil
}

type echoTool struct{}

func (echoTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Type: "function",
		Function: llm.ToolFunction{
			Name:        "echo",
			Description: "echo input",
			Parameters: map[string]any{
				"type":       "object",
				"properties": map[string]any{"text": map[string]any{"type": "string"}},
				"required":   []string{"text"},
			},
		},
	}
}

func (echoTool) Execute(_ context.Context, raw json.RawMessage) (string, error) {
	return string(raw), nil
}

func TestRunnerExecutesToolCallsAndReturnsFinalAnswer(t *testing.T) {
	client := &scriptedClient{responses: []llm.ChatResponse{
		{
			Model: "test-model",
			Message: llm.Message{
				Role: "assistant",
				ToolCalls: []llm.ToolCall{
					{
						ID:   "call-1",
						Type: "function",
						Function: llm.FunctionCall{
							Name:      "echo",
							Arguments: `{"text":"hello"}`,
						},
					},
				},
			},
			Usage: llm.Usage{PromptTokens: 10, CompletionTokens: 5},
		},
		{
			Model: "test-model",
			Message: llm.Message{
				Role:    "assistant",
				Content: "工具结果已收到。",
			},
			Usage: llm.Usage{PromptTokens: 12, CompletionTokens: 6},
		},
	}}
	runner := NewRunner(client, NewRegistry(echoTool{}), "test-model", 4)
	result, err := runner.Run(context.Background(), Request{
		Message: "use the tool",
		History: []llm.Message{{Role: "user", Content: "previous question"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Answer != "工具结果已收到。" {
		t.Fatalf("answer = %q", result.Answer)
	}
	if result.Steps != 2 {
		t.Fatalf("steps = %d", result.Steps)
	}
	if len(result.ToolCalls) != 1 || result.ToolCalls[0].Name != "echo" {
		t.Fatalf("tool calls = %+v", result.ToolCalls)
	}
	if result.InputTokens != 22 || result.OutputTokens != 11 {
		t.Fatalf("usage = %d/%d", result.InputTokens, result.OutputTokens)
	}
	if len(client.requests[0].Tools) != 1 {
		t.Fatal("tool definitions were not passed to the model")
	}
}

func TestRunnerStopsAtMaxSteps(t *testing.T) {
	response := llm.ChatResponse{
		Message: llm.Message{
			Role: "assistant",
			ToolCalls: []llm.ToolCall{
				{
					ID:   "call-1",
					Type: "function",
					Function: llm.FunctionCall{
						Name:      "echo",
						Arguments: `{"text":"loop"}`,
					},
				},
			},
		},
	}
	client := &scriptedClient{responses: []llm.ChatResponse{response, response}}
	runner := NewRunner(client, NewRegistry(echoTool{}), "test-model", 2)
	_, err := runner.Run(context.Background(), Request{Message: "loop"})
	if !errors.Is(err, ErrMaxSteps) {
		t.Fatalf("error = %v, want ErrMaxSteps", err)
	}
}

func TestRunnerStreamsDeltasAndDoneEvent(t *testing.T) {
	client := streamingClient{
		response: llm.ChatResponse{
			Model:   "stream-model",
			Message: llm.Message{Role: "assistant", Content: "streamed answer"},
			Usage:   llm.Usage{PromptTokens: 8, CompletionTokens: 3},
		},
		deltas: []llm.ChatDelta{
			{Content: "streamed "},
			{Content: "answer"},
		},
	}
	runner := NewRunner(client, nil, "stream-model", 3)
	var events []StreamEvent
	result, err := runner.RunStream(context.Background(), Request{Message: "stream this"}, func(_ context.Context, event StreamEvent) error {
		events = append(events, event)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Answer != "streamed answer" {
		t.Fatalf("answer = %q", result.Answer)
	}
	names := make([]string, 0, len(events))
	for _, event := range events {
		names = append(names, event.Type)
	}
	if !contains(names, "model_start") || !contains(names, "assistant_delta") || !contains(names, "done") {
		t.Fatalf("events = %v", names)
	}
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
