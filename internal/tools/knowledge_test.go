package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testKnowledgeBase(t *testing.T) *KnowledgeBase {
	t.Helper()
	root := t.TempDir()
	writeMarkdown(t, filepath.Join(root, "docs", "routing.md"), `# 多模型路由

多模型路由需要先做数据等级和预算硬约束，再计算质量、延迟和成本分数。
`)
	writeMarkdown(t, filepath.Join(root, "docs", "security.md"), `# Agent 安全

不可逆动作必须人工审批，并携带幂等键。
`)
	kb, err := NewKnowledgeBase(root)
	if err != nil {
		t.Fatal(err)
	}
	return kb
}

func writeMarkdown(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestKnowledgeSearch(t *testing.T) {
	kb := testKnowledgeBase(t)
	results := kb.Search("多模型路由 预算", 3)
	if len(results) == 0 {
		t.Fatal("expected search results")
	}
	if results[0].Path != "docs/routing.md" {
		t.Fatalf("top result = %q", results[0].Path)
	}
	if results[0].Title != "多模型路由" {
		t.Fatalf("title = %q", results[0].Title)
	}
}

func TestKnowledgeTools(t *testing.T) {
	kb := testKnowledgeBase(t)
	tools := kb.Tools()
	if len(tools) != 2 {
		t.Fatalf("tools = %d", len(tools))
	}

	search := tools[0]
	raw, _ := json.Marshal(map[string]any{"query": "人工审批", "top_k": 2})
	result, err := search.Execute(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result, "docs/security.md") {
		t.Fatalf("search result = %s", result)
	}

	read := tools[1]
	raw, _ = json.Marshal(map[string]any{"path": "docs/routing.md"})
	result, err = read.Execute(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result, "数据等级和预算硬约束") {
		t.Fatalf("read result = %s", result)
	}

	raw, _ = json.Marshal(map[string]any{"path": "../secret.md"})
	if _, err := read.Execute(context.Background(), raw); err == nil {
		t.Fatal("expected unknown document error")
	}
}
