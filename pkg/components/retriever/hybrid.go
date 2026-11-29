package retriever

import (
	"context"
	"sort"
	"strings"
	"unicode"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/document"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/embedding"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/vectorstore"
)

// Reranker 对候选文档二次排序。
type Reranker interface {
	Rerank(context.Context, string, []document.Document, int) ([]document.Document, error)
}

// VectorRetriever 用 Embedding + 向量库做相似度检索。
type VectorRetriever struct {
	Embedder embedding.Model
	Store    vectorstore.Store
}

// Retrieve 先嵌入查询，再做余弦相似度搜索。
func (r VectorRetriever) Retrieve(ctx context.Context, query string, limit int) ([]document.Document, error) {
	vector, err := r.Embedder.EmbedQuery(ctx, query)
	if err != nil {
		return nil, err
	}
	results, err := r.Store.SimilaritySearch(ctx, vector, limit)
	if err != nil {
		return nil, err
	}
	documents := make([]document.Document, 0, len(results))
	for _, result := range results {
		if result.Score <= 0 {
			continue
		}
		documents = append(documents, result.Document)
	}
	return documents, nil
}

// HybridRetriever 合并多个 Retriever 的结果（RRF），可选再过 Reranker。
type HybridRetriever struct {
	Retrievers []Retriever
	Reranker   Reranker
}

// Retrieve 对各子检索器做 Reciprocal Rank Fusion，再截断或重排到 limit。
func (r HybridRetriever) Retrieve(ctx context.Context, query string, limit int) ([]document.Document, error) {
	if limit <= 0 {
		limit = 5
	}
	type fused struct {
		document document.Document
		score    float64
	}
	candidates := make(map[string]fused)
	for _, child := range r.Retrievers {
		documents, err := child.Retrieve(ctx, query, max(limit*3, 10))
		if err != nil {
			return nil, err
		}
		// RRF: score += 1/(k+rank)，k=60。
		for rank, item := range documents {
			entry := candidates[item.ID]
			entry.document = item
			entry.score += 1.0 / float64(60+rank+1)
			candidates[item.ID] = entry
		}
	}
	merged := make([]fused, 0, len(candidates))
	for _, item := range candidates {
		merged = append(merged, item)
	}
	sort.Slice(merged, func(i, j int) bool {
		if merged[i].score != merged[j].score {
			return merged[i].score > merged[j].score
		}
		return merged[i].document.ID < merged[j].document.ID
	})
	documents := make([]document.Document, 0, min(len(merged), max(limit*3, limit)))
	for _, item := range merged {
		documents = append(documents, item.document)
	}
	if r.Reranker != nil {
		return r.Reranker.Rerank(ctx, query, documents, limit)
	}
	if len(documents) > limit {
		documents = documents[:limit]
	}
	return documents, nil
}

// KeywordReranker 用词项命中对融合结果做轻量重排。
type KeywordReranker struct{}

// Rerank 按查询词在标题/正文中的命中强度重排候选。
func (KeywordReranker) Rerank(
	ctx context.Context,
	query string,
	documents []document.Document,
	limit int,
) ([]document.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	terms := rerankTerms(query)
	type scored struct {
		document document.Document
		score    int
	}
	ranked := make([]scored, 0, len(documents))
	for _, item := range documents {
		title := strings.ToLower(item.Title())
		content := strings.ToLower(item.Content)
		score := 0
		for _, term := range terms {
			if strings.Contains(title, term) {
				score += 8
			}
			score += min(strings.Count(content, term), 5)
		}
		ranked = append(ranked, scored{document: item, score: score})
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].document.ID < ranked[j].document.ID
	})
	if limit <= 0 {
		limit = 5
	}
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	result := make([]document.Document, 0, len(ranked))
	for _, item := range ranked {
		result = append(result, item.document)
	}
	return result, nil
}

func rerankTerms(query string) []string {
	fields := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	})
	terms := make([]string, 0, len(fields)*3)
	for _, field := range fields {
		runes := []rune(field)
		if len(runes) < 2 {
			continue
		}
		terms = append(terms, field)
		if len(runes) > 3 {
			for index := 0; index < len(runes)-1; index++ {
				if unicode.Is(unicode.Han, runes[index]) && unicode.Is(unicode.Han, runes[index+1]) {
					terms = append(terms, string(runes[index:index+2]))
				}
			}
		}
	}
	return terms
}
