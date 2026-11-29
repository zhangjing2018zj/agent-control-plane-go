package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/zhangjing2018zj/agent-control-plane-go/internal/agent"
	"github.com/zhangjing2018zj/agent-control-plane-go/internal/controlplane"
	"github.com/zhangjing2018zj/agent-control-plane-go/internal/llm"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/persistence"
	durableruntime "github.com/zhangjing2018zj/agent-control-plane-go/pkg/runtime"
)

type fixedChatClient struct {
	answer string
}

func (c fixedChatClient) Chat(context.Context, llm.ChatRequest) (llm.ChatResponse, error) {
	return llm.ChatResponse{
		Model:   "deepseek-chat",
		Message: llm.Message{Role: "assistant", Content: c.answer},
		Usage:   llm.Usage{PromptTokens: 10, CompletionTokens: 5},
	}, nil
}

type fixedStreamingClient struct {
	answer string
}

func (c fixedStreamingClient) Chat(context.Context, llm.ChatRequest) (llm.ChatResponse, error) {
	return llm.ChatResponse{
		Model:   "deepseek-chat",
		Message: llm.Message{Role: "assistant", Content: c.answer},
		Usage:   llm.Usage{PromptTokens: 10, CompletionTokens: 5},
	}, nil
}

func (c fixedStreamingClient) ChatStream(
	ctx context.Context,
	request llm.ChatRequest,
	onDelta func(llm.ChatDelta) error,
) (llm.ChatResponse, error) {
	if err := onDelta(llm.ChatDelta{Content: "流式"}); err != nil {
		return llm.ChatResponse{}, err
	}
	if err := onDelta(llm.ChatDelta{Content: c.answer}); err != nil {
		return llm.ChatResponse{}, err
	}
	return c.Chat(ctx, request)
}

func testHandler(t *testing.T) http.Handler {
	t.Helper()
	catalog, err := controlplane.DefaultCatalog()
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(controlplane.NewEngine(catalog), logger)
}

func TestHealth(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	response := httptest.NewRecorder()
	testHandler(t).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if response.Header().Get("X-Request-ID") == "" {
		t.Fatal("missing X-Request-ID")
	}
	if response.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("missing Content-Security-Policy")
	}
}

func TestHealthReportsRealProviderMode(t *testing.T) {
	catalog, err := controlplane.DeepSeekCatalog()
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := NewWithOptions(controlplane.NewEngine(catalog), logger, Options{Simulation: false})
	request := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	var payload map[string]any
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if payload["simulation"] != false {
		t.Fatalf("simulation = %v, want false", payload["simulation"])
	}
}

func TestCatalog(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/catalog", nil)
	response := httptest.NewRecorder()
	testHandler(t).ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	var catalog controlplane.CatalogView
	if err := json.NewDecoder(response.Body).Decode(&catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog.Models) != 5 || len(catalog.Scenarios) != 6 {
		t.Fatalf("unexpected catalog sizes: models=%d scenarios=%d", len(catalog.Models), len(catalog.Scenarios))
	}
}

func TestRunRefund(t *testing.T) {
	handler := testHandler(t)
	for _, test := range []struct {
		name       string
		approved   bool
		wantStatus string
	}{
		{name: "unapproved", approved: false, wantStatus: "needs_approval"},
		{name: "approved", approved: true, wantStatus: "success"},
	} {
		t.Run(test.name, func(t *testing.T) {
			body, _ := json.Marshal(runRequest{Scenario: "refund", Approved: test.approved})
			request := httptest.NewRequest(http.MethodPost, "/api/run", bytes.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)

			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
			}
			var result controlplane.RunResult
			if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
				t.Fatal(err)
			}
			if result.Status != test.wantStatus {
				t.Fatalf("result status = %q, want %q", result.Status, test.wantStatus)
			}
		})
	}
}

func TestRunUnknownScenario(t *testing.T) {
	body := bytes.NewBufferString(`{"scenario":"missing"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/run", body)
	response := httptest.NewRecorder()
	testHandler(t).ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.Code)
	}
}

func TestRunRejectsMalformedBody(t *testing.T) {
	body := bytes.NewBufferString(`{"scenario":`)
	request := httptest.NewRequest(http.MethodPost, "/api/run", body)
	response := httptest.NewRecorder()
	testHandler(t).ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.Code)
	}
}

func TestUnsupportedMethod(t *testing.T) {
	request := httptest.NewRequest(http.MethodPatch, "/api/run", nil)
	response := httptest.NewRecorder()
	testHandler(t).ServeHTTP(response, request)
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", response.Code)
	}
}

func TestIndex(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	testHandler(t).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if !bytes.Contains(response.Body.Bytes(), []byte("Agent Control Plane")) {
		t.Fatal("index does not contain application title")
	}
}

func TestAgentChat(t *testing.T) {
	catalog, err := controlplane.DeepSeekCatalog()
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	runner := agent.NewRunner(fixedChatClient{answer: "这是 Agent 的回答。"}, nil, "deepseek-chat", 3)
	handler := NewWithOptions(controlplane.NewEngine(catalog), logger, Options{
		Simulation:       false,
		Agent:            runner,
		AgentModel:       "deepseek-chat",
		AgentModels:      []string{"deepseek-chat"},
		KnowledgeEnabled: true,
	})

	body := bytes.NewBufferString(`{"message":"Agent 如何设计？"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/agent/chat", body)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var result agent.Result
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Answer != "这是 Agent 的回答。" || result.Model != "deepseek-chat" {
		t.Fatalf("result = %+v", result)
	}
}

func TestAgentChatUnavailable(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/api/agent/chat", bytes.NewBufferString(`{"message":"hello"}`))
	response := httptest.NewRecorder()
	testHandler(t).ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", response.Code)
	}
}

func TestAgentRejectsUnknownModel(t *testing.T) {
	catalog, err := controlplane.DeepSeekCatalog()
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	runner := agent.NewRunner(fixedChatClient{answer: "answer"}, nil, "deepseek-chat", 3)
	handler := NewWithOptions(controlplane.NewEngine(catalog), logger, Options{
		Agent:       runner,
		AgentModel:  "deepseek-chat",
		AgentModels: []string{"deepseek-chat"},
	})
	body := bytes.NewBufferString(`{"message":"hello","model":"unknown-model"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/agent/chat", body)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", response.Code)
	}
}

func TestAgentStream(t *testing.T) {
	catalog, err := controlplane.DeepSeekCatalog()
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	runner := agent.NewRunner(fixedStreamingClient{answer: "回答"}, nil, "deepseek-chat", 3)
	handler := NewWithOptions(controlplane.NewEngine(catalog), logger, Options{
		Agent:       runner,
		AgentModel:  "deepseek-chat",
		AgentModels: []string{"deepseek-chat"},
	})
	body := bytes.NewBufferString(`{"message":"stream this"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/agent/stream", body)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	for _, fragment := range []string{"event: assistant_delta", "event: done", "流式", "回答"} {
		if !bytes.Contains(response.Body.Bytes(), []byte(fragment)) {
			t.Fatalf("stream body missing %q:\n%s", fragment, response.Body.String())
		}
	}
}

func TestDurableRunAPI(t *testing.T) {
	ctx := context.Background()
	store, err := persistence.Open(ctx, persistence.Config{
		Driver:       persistence.DriverSQLite,
		DSN:          "file:http_durable?mode=memory&cache=shared",
		MaxOpenConns: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	catalog, err := controlplane.DeepSeekCatalog()
	if err != nil {
		t.Fatal(err)
	}
	client := fixedChatClient{answer: "durable response"}
	normalRunner := agent.NewRunner(client, nil, "deepseek-chat", 3)
	durableRunner := durableruntime.NewDurableRunner(client, nil, store, 3)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := NewWithOptions(controlplane.NewEngine(catalog), logger, Options{
		Agent: normalRunner, AgentModel: "deepseek-chat",
		AgentModels: []string{"deepseek-chat"}, Durable: durableRunner, RunInline: true,
	})

	request := httptest.NewRequest(http.MethodPost, "/api/agent/runs", bytes.NewBufferString(`{"message":"hello"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("start status = %d, body = %s", response.Code, response.Body.String())
	}
	var run persistence.Run
	if err := json.NewDecoder(response.Body).Decode(&run); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		time.Sleep(10 * time.Millisecond)
		current, err := durableRunner.GetRun(ctx, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.Status == persistence.RunCompleted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run did not complete, status = %s", current.Status)
		}
	}
	eventsRequest := httptest.NewRequest(http.MethodGet, "/api/agent/runs/"+run.ID+"/events", nil)
	eventsResponse := httptest.NewRecorder()
	handler.ServeHTTP(eventsResponse, eventsRequest)
	if eventsResponse.Code != http.StatusOK || !bytes.Contains(eventsResponse.Body.Bytes(), []byte("done")) {
		t.Fatalf("events status = %d, body = %s", eventsResponse.Code, eventsResponse.Body.String())
	}
}
