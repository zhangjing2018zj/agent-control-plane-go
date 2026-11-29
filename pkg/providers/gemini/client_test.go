package gemini

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/llm"
)

func TestChat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "test-key" {
			t.Fatalf("api key = %q", r.URL.Query().Get("key"))
		}
		var request geminiRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if len(request.Contents) != 1 || request.SystemInstruction == nil {
			t.Fatalf("request = %+v", request)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{{
				"content": map[string]any{
					"role": "model", "parts": []map[string]any{{"text": "hello"}},
				},
			}},
			"usageMetadata": map[string]int{"promptTokenCount": 7, "candidatesTokenCount": 2},
		})
	}))
	defer server.Close()
	client, err := New(Config{BaseURL: server.URL, APIKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Chat(context.Background(), llm.ChatRequest{
		Model: "gemini-test",
		Messages: []llm.Message{
			{Role: "system", Content: "system"},
			{Role: "user", Content: "hello"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.Message.Content != "hello" || response.Usage.PromptTokens != 7 {
		t.Fatalf("response = %+v", response)
	}
}
