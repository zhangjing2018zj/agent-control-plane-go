// Package vectorstore 定义与供应商无关的向量存储接口。
package vectorstore

import (
	"context"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/document"
)

// SearchResult 是一次相似度检索命中。
type SearchResult struct {
	Document document.Document
	Score    float64
}

// Store 支持写入向量并按查询向量做相似度搜索。
type Store interface {
	Add(context.Context, [][]float32, []document.Document) error
	SimilaritySearch(context.Context, []float32, int) ([]SearchResult, error)
}
