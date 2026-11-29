// Package tools 提供 Agent 可调用的本地工具实现。
// 当前知识库基于 Markdown，并接入切分、Embedding、向量与混合检索组件。
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zhangjing2018zj/agent-control-plane-go/internal/agent"
	"github.com/zhangjing2018zj/agent-control-plane-go/internal/llm"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/document"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/embedding"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/retriever"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/textsplitter"
	"github.com/zhangjing2018zj/agent-control-plane-go/pkg/components/vectorstore"
)

const (
	maxDocumentBytes = 1 << 20   // 单文件索引上限
	maxReadBytes     = 200 << 10 // read_document 返回上限
	snippetRadius    = 160       // 检索片段前后字符半径
)

type knowledgeDocument struct {
	path    string
	title   string
	content string
	lower   string
}

// KnowledgeBase 扫描 Markdown、建立混合检索器，并向 Agent 暴露 search/read 工具。
type KnowledgeBase struct {
	root      string
	documents map[string]knowledgeDocument
	retriever retriever.Retriever
}

// NewKnowledgeBase 加载 Markdown、切分入库，并组装关键词+向量的混合检索器。
func NewKnowledgeBase(root string) (*KnowledgeBase, error) {
	return NewKnowledgeBaseWithVectorStore(context.Background(), root, nil)
}

// NewKnowledgeBaseWithVectorStore 允许多个 Worker 使用同一个共享向量库。
func NewKnowledgeBaseWithVectorStore(
	ctx context.Context,
	root string,
	store vectorstore.Store,
) (*KnowledgeBase, error) {
	root = filepath.Clean(strings.TrimSpace(root))
	if root == "" {
		return nil, errors.New("knowledge directory is required")
	}
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	loaded, err := (document.MarkdownLoader{
		Root:     absoluteRoot,
		MaxBytes: maxDocumentBytes,
	}).Load(ctx)
	if err != nil {
		return nil, err
	}
	if len(loaded) == 0 {
		return nil, errors.New("knowledge directory contains no Markdown documents")
	}
	kb := &KnowledgeBase{
		root:      absoluteRoot,
		documents: make(map[string]knowledgeDocument),
	}
	splitter := textsplitter.NewRecursiveCharacterSplitter(1200, 120)
	chunks := make([]document.Document, 0, len(loaded)*4)
	for _, loadedDocument := range loaded {
		source := loadedDocument.Source()
		kb.documents[source] = knowledgeDocument{
			path:    source,
			title:   loadedDocument.Title(),
			content: loadedDocument.Content,
			lower:   strings.ToLower(loadedDocument.Content),
		}
		chunks = append(chunks, splitter.Split(loadedDocument)...)
	}
	embedder := embedding.NewHashModel(384)
	texts := make([]string, len(chunks))
	for index := range chunks {
		texts[index] = chunks[index].Content
	}
	vectors, err := embedder.EmbedDocuments(ctx, texts)
	if err != nil {
		return nil, fmt.Errorf("embed knowledge chunks: %w", err)
	}
	if store == nil {
		store = vectorstore.NewMemoryStore()
	}
	if err := store.Add(ctx, vectors, chunks); err != nil {
		return nil, fmt.Errorf("index knowledge vectors: %w", err)
	}
	kb.retriever = retriever.HybridRetriever{
		Retrievers: []retriever.Retriever{
			retriever.KeywordRetriever{Documents: chunks},
			retriever.VectorRetriever{Embedder: embedder, Store: store},
		},
		Reranker: retriever.KeywordReranker{},
	}
	return kb, nil
}

// Tools 返回 search_agentguide 与 read_document。
func (k *KnowledgeBase) Tools() []agent.Tool {
	return []agent.Tool{
		&knowledgeSearchTool{kb: k},
		&documentReadTool{kb: k},
	}
}

type knowledgeSearchTool struct {
	kb *KnowledgeBase
}

func (t *knowledgeSearchTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Type: "function",
		Function: llm.ToolFunction{
			Name:        "search_agentguide",
			Description: "搜索本地 AgentGuide Markdown 知识库，返回最相关文档路径、标题和片段。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{
						"type":        "string",
						"description": "要检索的中文或英文问题或关键词",
					},
					"top_k": map[string]any{
						"type":        "integer",
						"description": "返回结果数量，1 到 10",
						"minimum":     1,
						"maximum":     10,
					},
				},
				"required":             []string{"query"},
				"additionalProperties": false,
			},
		},
	}
}

type searchArguments struct {
	Query string `json:"query"`
	TopK  int    `json:"top_k"`
}

func (t *knowledgeSearchTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var arguments searchArguments
	if err := json.Unmarshal(raw, &arguments); err != nil {
		return "", fmt.Errorf("decode search arguments: %w", err)
	}
	arguments.Query = strings.TrimSpace(arguments.Query)
	if arguments.Query == "" {
		return "", errors.New("query is required")
	}
	if arguments.TopK <= 0 {
		arguments.TopK = 5
	}
	arguments.TopK = min(arguments.TopK, 10)
	results := t.kb.Search(arguments.Query, arguments.TopK)
	payload := map[string]any{
		"query":   arguments.Query,
		"count":   len(results),
		"results": results,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

type documentReadTool struct {
	kb *KnowledgeBase
}

func (t *documentReadTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Type: "function",
		Function: llm.ToolFunction{
			Name:        "read_document",
			Description: "读取搜索结果中的 AgentGuide Markdown 文档原文。参数必须是知识库相对路径。",
			Parameters: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"path": map[string]any{
						"type":        "string",
						"description": "search_agentguide 返回的相对路径，例如 docs/02-tech-stack/27-agent-harness-engineering.md",
					},
				},
				"required":             []string{"path"},
				"additionalProperties": false,
			},
		},
	}
}

type readArguments struct {
	Path string `json:"path"`
}

func (t *documentReadTool) Execute(ctx context.Context, raw json.RawMessage) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var arguments readArguments
	if err := json.Unmarshal(raw, &arguments); err != nil {
		return "", fmt.Errorf("decode read arguments: %w", err)
	}
	path := filepath.ToSlash(filepath.Clean(arguments.Path))
	document, ok := t.kb.documents[path]
	if !ok {
		return "", fmt.Errorf("document %q is not in the indexed knowledge base", arguments.Path)
	}
	content := document.content
	truncated := false
	if len(content) > maxReadBytes {
		content = content[:maxReadBytes]
		truncated = true
	}
	return fmt.Sprintf("# %s\nPath: %s\nTruncated: %t\n\n%s", document.title, document.path, truncated, content), nil
}

type SearchResult struct {
	Path    string `json:"path"`
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
	Score   int    `json:"score"`
}

func (k *KnowledgeBase) Search(query string, limit int) []SearchResult {
	if limit <= 0 {
		limit = 5
	}
	query = strings.TrimSpace(query)
	documents, err := k.retriever.Retrieve(context.Background(), query, limit)
	if err != nil {
		return []SearchResult{}
	}
	terms := queryTerms(strings.ToLower(query))
	results := make([]SearchResult, 0, len(documents))
	seen := make(map[string]struct{}, len(documents))
	for index, item := range documents {
		path := item.Source()
		if path == "" {
			path = item.ID
		}
		if _, exists := seen[path]; exists {
			continue
		}
		seen[path] = struct{}{}
		results = append(results, SearchResult{
			Path:    path,
			Title:   item.Title(),
			Snippet: snippet(item.Content, terms),
			Score:   len(documents) - index,
		})
	}
	return results
}

func queryTerms(query string) []string {
	fields := strings.FieldsFunc(query, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
	})
	seen := make(map[string]struct{})
	terms := make([]string, 0, len(fields)*4)
	add := func(term string) {
		term = strings.TrimSpace(term)
		if utf8.RuneCountInString(term) < 2 {
			return
		}
		if _, exists := seen[term]; exists {
			return
		}
		seen[term] = struct{}{}
		terms = append(terms, term)
	}
	for _, field := range fields {
		lower := strings.ToLower(field)
		add(lower)
		runes := []rune(lower)
		if len(runes) > 3 && containsCJK(lower) {
			for index := 0; index < len(runes)-1; index++ {
				if unicode.Is(unicode.Han, runes[index]) && unicode.Is(unicode.Han, runes[index+1]) {
					add(string(runes[index : index+2]))
				}
			}
		}
	}
	return terms
}

func containsCJK(value string) bool {
	for _, r := range value {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func snippet(content string, terms []string) string {
	lower := strings.ToLower(content)
	position := -1
	for _, term := range terms {
		if index := strings.Index(lower, term); index >= 0 && (position < 0 || index < position) {
			position = index
		}
	}
	if position < 0 {
		position = 0
	}
	runes := []rune(content)
	runePosition := utf8.RuneCountInString(content[:min(position, len(content))])
	start := max(0, runePosition-snippetRadius)
	end := min(len(runes), runePosition+snippetRadius)
	text := strings.ReplaceAll(string(runes[start:end]), "\n", " ")
	text = strings.Join(strings.Fields(text), " ")
	if start > 0 {
		text = "..." + text
	}
	if end < len(runes) {
		text += "..."
	}
	return text
}
