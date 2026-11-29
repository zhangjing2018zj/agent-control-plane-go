package vectorstore

import (
	"context"
	"errors"
	"sort"
	"sync"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/document"
)

// MemoryStore 是线程安全的内存向量库，使用余弦相似度。
type MemoryStore struct {
	mu        sync.RWMutex
	dimension int
	items     []memoryItem
}

type memoryItem struct {
	vector   []float32
	document document.Document
}

// NewMemoryStore 创建空的内存向量库。
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{}
}

// Add 写入向量与文档；维度必须与库内已有向量一致。
func (s *MemoryStore) Add(ctx context.Context, vectors [][]float32, documents []document.Document) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(vectors) != len(documents) {
		return errors.New("vector and document counts do not match")
	}
	if len(vectors) == 0 {
		return nil
	}
	dimension := len(vectors[0])
	if dimension == 0 {
		return errors.New("embedding vector cannot be empty")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dimension == 0 {
		s.dimension = dimension
	}
	if s.dimension != dimension {
		return errors.New("embedding dimensions do not match the store")
	}
	for index, vector := range vectors {
		if len(vector) != dimension {
			return errors.New("embedding dimensions do not match")
		}
		s.items = append(s.items, memoryItem{
			vector:   append([]float32(nil), vector...),
			document: documents[index],
		})
	}
	return nil
}

// SimilaritySearch 按余弦相似度返回 Top-K。
func (s *MemoryStore) SimilaritySearch(
	ctx context.Context,
	query []float32,
	limit int,
) ([]SearchResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 5
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.dimension == 0 {
		return []SearchResult{}, nil
	}
	if len(query) != s.dimension {
		return nil, errors.New("query embedding dimensions do not match the store")
	}
	results := make([]SearchResult, 0, len(s.items))
	for _, item := range s.items {
		results = append(results, SearchResult{
			Document: item.document,
			Score:    cosineSimilarity(query, item.vector),
		})
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		return results[i].Document.ID < results[j].Document.ID
	})
	if len(results) > limit {
		results = results[:limit]
	}
	return results, nil
}

func (s *MemoryStore) Size() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.items)
}

func cosineSimilarity(left, right []float32) float64 {
	var dot, leftNorm, rightNorm float64
	for index := range left {
		l := float64(left[index])
		r := float64(right[index])
		dot += l * r
		leftNorm += l * l
		rightNorm += r * r
	}
	if leftNorm == 0 || rightNorm == 0 {
		return 0
	}
	return dot / (sqrt(leftNorm) * sqrt(rightNorm))
}

func sqrt(value float64) float64 {
	if value <= 0 {
		return 0
	}
	current := value
	for range 12 {
		current = 0.5 * (current + value/current)
	}
	return current
}
