package document

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMarkdownLoader(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "agent.md"), []byte("# Agent 架构\n\nContent"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "docs", "ignore.txt"), []byte("ignore"), 0o600); err != nil {
		t.Fatal(err)
	}
	documents, err := (MarkdownLoader{Root: root}).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) != 1 {
		t.Fatalf("documents = %d", len(documents))
	}
	if documents[0].Title() != "Agent 架构" || documents[0].Source() != "docs/agent.md" {
		t.Fatalf("document = %+v", documents[0])
	}
}
