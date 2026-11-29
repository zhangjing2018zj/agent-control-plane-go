package prompt

import (
	"strings"
	"testing"
)

func TestTemplateFormat(t *testing.T) {
	template := New("问题：{{.question}}\n上下文：{{.context}}")
	output, err := template.Format(map[string]any{
		"question": "Agent 如何设计？",
		"context":  "使用 Harness。",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output, "Agent 如何设计") || !strings.Contains(output, "Harness") {
		t.Fatalf("output = %q", output)
	}
}

func TestTemplateMissingValue(t *testing.T) {
	if _, err := New("{{.missing}}").Format(map[string]any{}); err == nil {
		t.Fatal("expected missing value error")
	}
}
