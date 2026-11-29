// Package retriever 定义文档检索接口，并提供关键词、向量与混合检索实现。
package retriever

import (
	"context"
	"sort"
	"strings"
	"unicode"

	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/document"
)

// Retriever 按查询返回最多 limit 篇相关文档。
type Retriever interface {
	Retrieve(context.Context, string, int) ([]document.Document, error)
}

// KeywordRetriever 对内存文档做词项打分检索。
type KeywordRetriever struct {
	Documents []document.Document
}

// Retrieve 按标题与正文命中计分，返回 Top-K。
func (r KeywordRetriever) Retrieve(ctx context.Context, query string, limit int) ([]document.Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 5
	}
	terms := searchTerms(query)
	type scored struct {
		document document.Document
		score    int
	}
	results := make([]scored, 0)
	for _, item := range r.Documents {
		title := strings.ToLower(item.Title())
		content := strings.ToLower(item.Content)
		score := 0
		for _, term := range terms {
			if strings.Contains(title, term) {
				score += 10
			}
			score += min(strings.Count(content, term), 8)
		}
		if score > 0 {
			results = append(results, scored{document: item, score: score})
		}
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].score != results[j].score {
			return results[i].score > results[j].score
		}
		return results[i].document.ID < results[j].document.ID
	})
	if len(results) > limit {
		results = results[:limit]
	}
	documents := make([]document.Document, 0, len(results))
	for _, result := range results {
		documents = append(documents, result.document)
	}
	return documents, nil
}

func searchTerms(query string) []string {
	fields := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	})
	seen := make(map[string]struct{})
	terms := make([]string, 0, len(fields)*2)
	for _, field := range fields {
		if len([]rune(field)) < 2 {
			continue
		}
		if _, ok := seen[field]; !ok {
			seen[field] = struct{}{}
			terms = append(terms, field)
		}
	}
	return terms
}
