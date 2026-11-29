package textsplitter

import (
	"strings"
	"testing"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/document"
)

func TestRecursiveSplitterPreservesMetadataAndBounds(t *testing.T) {
	splitter := NewRecursiveCharacterSplitter(20, 4)
	input := document.Document{
		ID:      "doc",
		Content: strings.Repeat("多模型路由需要预算和安全策略。\n", 8),
		Metadata: map[string]string{
			"source": "docs/routing.md",
		},
	}
	chunks := splitter.Split(input)
	if len(chunks) < 2 {
		t.Fatalf("chunks = %d", len(chunks))
	}
	for _, chunk := range chunks {
		if chunk.Metadata["source"] != "docs/routing.md" {
			t.Fatalf("metadata = %+v", chunk.Metadata)
		}
		if len([]rune(chunk.Content)) > 20 {
			t.Fatalf("chunk too large: %d", len([]rune(chunk.Content)))
		}
	}
}
