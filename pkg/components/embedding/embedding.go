// Package embedding 定义与供应商无关的向量化接口。
package embedding

import "context"

// Model 负责文档与查询的向量化，供向量检索使用。
type Model interface {
	EmbedDocuments(context.Context, []string) ([][]float32, error)
	EmbedQuery(context.Context, string) ([]float32, error)
}
