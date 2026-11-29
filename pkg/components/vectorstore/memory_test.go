package vectorstore

import (
	"context"
	"testing"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/document"
)

func TestMemoryStore(t *testing.T) {
	store := NewMemoryStore()
	err := store.Add(context.Background(), [][]float32{
		{1, 0},
		{0, 1},
	}, []document.Document{
		{ID: "left", Content: "left"},
		{ID: "right", Content: "right"},
	})
	if err != nil {
		t.Fatal(err)
	}
	results, err := store.SimilaritySearch(context.Background(), []float32{0.9, 0.1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Document.ID != "left" {
		t.Fatalf("results = %+v", results)
	}
	if store.Size() != 2 {
		t.Fatalf("size = %d", store.Size())
	}
}
