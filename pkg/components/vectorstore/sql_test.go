package vectorstore

import (
	"context"
	"database/sql"
	"testing"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/document"
	_ "modernc.org/sqlite"
)

func TestSQLVectorStore(t *testing.T) {
	db, err := sql.Open("sqlite", "file:vector_store_test?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	store := NewSQLStore(db, "sqlite", "test")
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	docs := []document.Document{
		{ID: "left", Content: "left", Metadata: map[string]string{"title": "Left"}},
		{ID: "right", Content: "right", Metadata: map[string]string{"title": "Right"}},
	}
	if err := store.Add(context.Background(), [][]float32{{1, 0}, {0, 1}}, docs); err != nil {
		t.Fatal(err)
	}
	results, err := store.SimilaritySearch(context.Background(), []float32{0.9, 0.1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Document.ID != "left" {
		t.Fatalf("results = %+v", results)
	}
}
