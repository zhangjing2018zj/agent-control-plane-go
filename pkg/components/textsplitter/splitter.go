// Package textsplitter 提供无第三方依赖的文档切分器。
package textsplitter

import (
	"strings"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/document"
)

// Splitter 将长文档切成带 chunk 元数据的子文档。
type Splitter interface {
	Split(document.Document) []document.Document
}

// RecursiveCharacterSplitter 按分隔符优先、字符长度约束递归切分，并保留 overlap。
type RecursiveCharacterSplitter struct {
	ChunkSize  int
	Overlap    int
	Separators []string
}

// NewRecursiveCharacterSplitter 使用中英常见分隔符作为默认边界。
func NewRecursiveCharacterSplitter(chunkSize, overlap int) RecursiveCharacterSplitter {
	if chunkSize <= 0 {
		chunkSize = 1000
	}
	if overlap < 0 || overlap >= chunkSize {
		overlap = min(100, chunkSize/10)
	}
	return RecursiveCharacterSplitter{
		ChunkSize:  chunkSize,
		Overlap:    overlap,
		Separators: []string{"\n\n", "\n", "。", ". ", " "},
	}
}

// Split 按 ChunkSize/Overlap 切分；短文档原样返回。
func (s RecursiveCharacterSplitter) Split(input document.Document) []document.Document {
	runes := []rune(strings.TrimSpace(input.Content))
	if len(runes) == 0 {
		return nil
	}
	if len(runes) <= s.ChunkSize {
		copy := input
		copy.Metadata = cloneMetadata(input.Metadata)
		copy.Metadata["chunk"] = "0"
		return []document.Document{copy}
	}
	chunks := make([]document.Document, 0, len(runes)/max(1, s.ChunkSize-s.Overlap)+1)
	for start, index := 0, 0; start < len(runes); index++ {
		end := min(len(runes), start+s.ChunkSize)
		if end < len(runes) {
			end = findBoundary(runes, start, end, s.Separators)
		}
		if end <= start {
			end = min(len(runes), start+s.ChunkSize)
		}
		content := strings.TrimSpace(string(runes[start:end]))
		if content != "" {
			metadata := cloneMetadata(input.Metadata)
			metadata["chunk"] = itoa(index)
			chunks = append(chunks, document.Document{
				ID:       input.ID + "#" + itoa(index),
				Content:  content,
				Metadata: metadata,
			})
		}
		if end >= len(runes) {
			break
		}
		next := end - s.Overlap
		if next <= start {
			next = end
		}
		start = next
	}
	return chunks
}

func findBoundary(runes []rune, start, end int, separators []string) int {
	lowerBound := max(start, end-max(1, (end-start)/4))
	for _, separator := range separators {
		separatorRunes := []rune(separator)
		if len(separatorRunes) == 0 {
			continue
		}
		for index := end - len(separatorRunes); index >= lowerBound; index-- {
			if string(runes[index:index+len(separatorRunes)]) == separator {
				return index + len(separatorRunes)
			}
		}
	}
	return end
}

func cloneMetadata(input map[string]string) map[string]string {
	copy := make(map[string]string, len(input)+1)
	for key, value := range input {
		copy[key] = value
	}
	return copy
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	buffer := make([]byte, 0, 12)
	for value > 0 {
		buffer = append(buffer, byte('0'+value%10))
		value /= 10
	}
	for left, right := 0, len(buffer)-1; left < right; left, right = left+1, right-1 {
		buffer[left], buffer[right] = buffer[right], buffer[left]
	}
	return string(buffer)
}
