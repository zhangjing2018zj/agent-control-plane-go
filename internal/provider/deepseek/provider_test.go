package deepseek

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zhangjing2018zj/agent-control-plane-go/internal/controlplane"
	"github.com/zhangjing2018zj/agent-control-plane-go/internal/llm"
)

func testModel() controlplane.ModelSpec {
	return controlplane.ModelSpec{
		ID:       "deepseek-chat",
		Provider: "DeepSeek",
		Region:   "global",
		Capabilities: []string{
			"reasoning",
			"tool_calling",
			"structured_output",
			"long_context",
		},
		Quality:   0.9,
		LatencyMS: 1200,
		TrustZone: "approved-cloud",
	}
}

func TestInvokeSuccess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Fatalf("authorization = %q", got)
		}
		var request chatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.Model != "deepseek-chat" {
			t.Fatalf("model = %q", request.Model)
		}
		if len(request.Messages) != 2 || request.Messages[1].Content != "plan this" {
			t.Fatalf("messages = %+v", request.Messages)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"id":"chatcmpl-test",
			"model":"deepseek-chat",
			"choices":[{"message":{"content":"controlled plan"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":123,"completion_tokens":45,"total_tokens":168}
		}`))
	}))
	defer server.Close()

	provider, err := New(Config{
		APIKey:  "test-key",
		BaseURL: server.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := provider.Invoke(context.Background(), testModel(), controlplane.RouteRequest{
		Task:                  "plan this",
		EstimatedInputTokens:  100,
		EstimatedOutputTokens: 40,
	}, "research")
	if err != nil {
		t.Fatal(err)
	}
	if result.Content != "controlled plan" {
		t.Fatalf("content = %q", result.Content)
	}
	if result.InputTokens != 123 || result.OutputTokens != 45 {
		t.Fatalf("usage = %d/%d", result.InputTokens, result.OutputTokens)
	}
}

func TestInvokeAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limited","type":"rate_limit"}}`))
	}))
	defer server.Close()

	provider, err := New(Config{APIKey: "test-key", BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	_, err = provider.Invoke(context.Background(), testModel(), controlplane.RouteRequest{
		Task: "plan this",
	}, "research")
	var apiError *APIError
	if !errors.As(err, &apiError) {
		t.Fatalf("error = %v, want APIError", err)
	}
	if !apiError.Retryable() {
		t.Fatal("429 should be retryable")
	}
	if strings.Contains(err.Error(), "test-key") {
		t.Fatal("error leaked API key")
	}
}

func TestNewValidation(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Fatal("expected missing key error")
	}
	if _, err := New(Config{APIKey: "key", BaseURL: "ftp://example.com"}); err == nil {
		t.Fatal("expected invalid scheme error")
	}
}

func TestInvokeMalformedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[]}`))
	}))
	defer server.Close()
	provider, err := New(Config{APIKey: "test-key", BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	_, err = provider.Invoke(context.Background(), testModel(), controlplane.RouteRequest{
		Task: "plan this",
	}, "research")
	if err == nil {
		t.Fatal("expected no-choices error")
	}
}

func TestChatParsesToolCalls(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request chatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if len(request.Tools) != 1 || request.Tools[0].Function.Name != "search_agentguide" {
			t.Fatalf("tools = %+v", request.Tools)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"model":"deepseek-chat",
			"choices":[{
				"message":{
					"role":"assistant",
					"tool_calls":[{
						"id":"call-1",
						"type":"function",
						"function":{"name":"search_agentguide","arguments":"{\"query\":\"Agent 架构\"}"}
					}]
				},
				"finish_reason":"tool_calls"
			}],
			"usage":{"prompt_tokens":50,"completion_tokens":20,"total_tokens":70}
		}`))
	}))
	defer server.Close()

	provider, err := New(Config{APIKey: "test-key", BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	response, err := provider.Chat(context.Background(), llm.ChatRequest{
		Model: "deepseek-chat",
		Messages: []llm.Message{
			{Role: "user", Content: "Agent 如何设计？"},
		},
		Tools: []llm.ToolDefinition{
			{
				Type: "function",
				Function: llm.ToolFunction{
					Name:        "search_agentguide",
					Description: "search docs",
					Parameters:  map[string]any{"type": "object"},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.FinishReason != "tool_calls" || len(response.Message.ToolCalls) != 1 {
		t.Fatalf("response = %+v", response)
	}
	if response.Message.ToolCalls[0].Function.Name != "search_agentguide" {
		t.Fatalf("tool call = %+v", response.Message.ToolCalls[0])
	}
}

func TestChatStreamParsesDeltasAndToolCalls(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(
			"data: {\"id\":\"stream-1\",\"model\":\"deepseek-chat\",\"choices\":[{\"delta\":{\"content\":\"hello \"}}]}\n\n" +
				"data: {\"id\":\"stream-1\",\"model\":\"deepseek-chat\",\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call-1\",\"type\":\"function\",\"function\":{\"name\":\"search_agentguide\",\"arguments\":\"{\\\"query\\\":\\\"Agent\\\"}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n" +
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":10,\"total_tokens\":30}}\n\n" +
				"data: [DONE]\n\n",
		))
	}))
	defer server.Close()

	provider, err := New(Config{APIKey: "test-key", BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	var content string
	response, err := provider.ChatStream(context.Background(), llm.ChatRequest{
		Model:    "deepseek-chat",
		Messages: []llm.Message{{Role: "user", Content: "search"}},
	}, func(delta llm.ChatDelta) error {
		content += delta.Content
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if content != "hello " {
		t.Fatalf("streamed content = %q", content)
	}
	if len(response.Message.ToolCalls) != 1 || response.Message.ToolCalls[0].Function.Name != "search_agentguide" {
		t.Fatalf("tool calls = %+v", response.Message.ToolCalls)
	}
	if response.Usage.PromptTokens != 20 || response.Usage.CompletionTokens != 10 {
		t.Fatalf("usage = %+v", response.Usage)
	}
}

func TestProviderRunsThroughControlPlane(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"model":"deepseek-chat",
			"choices":[{"message":{"content":"search internal references first"},"finish_reason":"stop"}],
			"usage":{"prompt_tokens":321,"completion_tokens":54,"total_tokens":375}
		}`))
	}))
	defer server.Close()

	provider, err := New(Config{APIKey: "test-key", BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := controlplane.DeepSeekCatalog()
	if err != nil {
		t.Fatal(err)
	}
	engine := controlplane.NewEngineWithProvider(catalog, func() controlplane.ModelProvider {
		return provider
	})
	result, err := engine.Run(context.Background(), "research", false)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "success" {
		t.Fatalf("status = %q", result.Status)
	}
	if result.Metrics.InputTokens != 321 || result.Metrics.OutputTokens != 54 {
		t.Fatalf("metrics tokens = %d/%d", result.Metrics.InputTokens, result.Metrics.OutputTokens)
	}
	wantCost := (321*0.28 + 54*1.10) / 1_000_000
	if math.Abs(result.Metrics.CostUSD-wantCost) > 1e-9 {
		t.Fatalf("cost = %.9f, want %.9f", result.Metrics.CostUSD, wantCost)
	}
	if result.Route.Selected == nil || result.Route.Selected.Model != "deepseek-chat" {
		t.Fatalf("route = %+v", result.Route.Selected)
	}
}
