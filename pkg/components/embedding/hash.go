package embedding

import (
	"context"
	"hash/fnv"
	"math"
	"strings"
	"unicode"
)

// HashModel 是确定性、无依赖的哈希向量实现。
// 适合离线示例与测试，不能替代语义 Embedding 模型。
type HashModel struct {
	Dimensions int
}

// NewHashModel 默认 384 维。
func NewHashModel(dimensions int) HashModel {
	if dimensions <= 0 {
		dimensions = 384
	}
	return HashModel{Dimensions: dimensions}
}

func (m HashModel) EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error) {
	vectors := make([][]float32, 0, len(texts))
	for _, text := range texts {
		vector, err := m.EmbedQuery(ctx, text)
		if err != nil {
			return nil, err
		}
		vectors = append(vectors, vector)
	}
	return vectors, nil
}

func (m HashModel) EmbedQuery(ctx context.Context, text string) ([]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dimensions := m.Dimensions
	if dimensions <= 0 {
		dimensions = 384
	}
	vector := make([]float32, dimensions)
	for _, term := range embeddingTerms(text) {
		hasher := fnv.New64a()
		_, _ = hasher.Write([]byte(term))
		value := hasher.Sum64()
		index := int(value % uint64(dimensions))
		sign := float32(1)
		if value&(1<<63) != 0 {
			sign = -1
		}
		vector[index] += sign
	}
	normalize(vector)
	return vector, nil
}

func embeddingTerms(text string) []string {
	lower := strings.ToLower(text)
	fields := strings.FieldsFunc(lower, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	terms := make([]string, 0, len(fields)*4)
	for _, field := range fields {
		runes := []rune(field)
		if len(runes) == 0 {
			continue
		}
		terms = append(terms, field)
		if len(runes) > 2 {
			for index := 0; index < len(runes)-1; index++ {
				terms = append(terms, string(runes[index:index+2]))
			}
		}
	}
	return terms
}

func normalize(vector []float32) {
	var sum float64
	for _, value := range vector {
		sum += float64(value * value)
	}
	if sum == 0 {
		return
	}
	length := float32(math.Sqrt(sum))
	for index := range vector {
		vector[index] /= length
	}
}
