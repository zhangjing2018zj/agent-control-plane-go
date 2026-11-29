package embedding

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHashModelIsDeterministicAndNormalized(t *testing.T) {
	model := NewHashModel(32)
	first, err := model.EmbedQuery(context.Background(), "多模型路由和 Agent 安全")
	if err != nil {
		t.Fatal(err)
	}
	second, err := model.EmbedQuery(context.Background(), "多模型路由和 Agent 安全")
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 32 {
		t.Fatalf("dimensions = %d", len(first))
	}
	for index := range first {
		if first[index] != second[index] {
			t.Fatalf("embedding changed at index %d", index)
		}
	}
}

func TestOpenAICompatible(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/embeddings" {
			t.Fatalf("path = %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Fatalf("authorization = %q", r.Header.Get("Authorization"))
		}
		var request embeddingRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.Model != "embedding-model" || len(request.Input) != 2 {
			t.Fatalf("request = %+v", request)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"index": 0, "embedding": []float32{1, 0}},
				{"index": 1, "embedding": []float32{0, 1}},
			},
		})
	}))
	defer server.Close()

	model, err := NewOpenAICompatible(OpenAICompatibleConfig{
		BaseURL: server.URL,
		APIKey:  "test-key",
		Model:   "embedding-model",
	})
	if err != nil {
		t.Fatal(err)
	}
	vectors, err := model.EmbedDocuments(context.Background(), []string{"one", "two"})
	if err != nil {
		t.Fatal(err)
	}
	if len(vectors) != 2 || vectors[0][0] != 1 || vectors[1][1] != 1 {
		t.Fatalf("vectors = %+v", vectors)
	}
}
