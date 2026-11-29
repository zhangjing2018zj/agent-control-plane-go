package retriever

import (
	"context"
	"testing"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/document"
)

func TestKeywordRetriever(t *testing.T) {
	retriever := KeywordRetriever{Documents: []document.Document{
		{ID: "routing", Content: "多模型路由和预算控制", Metadata: map[string]string{"title": "多模型路由"}},
		{ID: "security", Content: "人工审批和幂等键", Metadata: map[string]string{"title": "Agent 安全"}},
	}}
	results, err := retriever.Retrieve(context.Background(), "模型路由", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].ID != "routing" {
		t.Fatalf("results = %+v", results)
	}
}
