package retriever

import (
	"context"
	"testing"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/document"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/embedding"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/vectorstore"
)

func TestHybridRetrieverWithVectorAndKeyword(t *testing.T) {
	documents := []document.Document{
		{ID: "routing", Content: "多模型路由需要预算控制", Metadata: map[string]string{"title": "多模型路由"}},
		{ID: "security", Content: "不可逆操作需要人工审批", Metadata: map[string]string{"title": "Agent 安全"}},
	}
	model := embedding.NewHashModel(64)
	vectors, err := model.EmbedDocuments(context.Background(), []string{documents[0].Content, documents[1].Content})
	if err != nil {
		t.Fatal(err)
	}
	store := vectorstore.NewMemoryStore()
	if err := store.Add(context.Background(), vectors, documents); err != nil {
		t.Fatal(err)
	}
	retriever := HybridRetriever{
		Retrievers: []Retriever{
			KeywordRetriever{Documents: documents},
			VectorRetriever{Embedder: model, Store: store},
		},
		Reranker: KeywordReranker{},
	}
	results, err := retriever.Retrieve(context.Background(), "模型路由", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].ID != "routing" {
		t.Fatalf("results = %+v", results)
	}
}
