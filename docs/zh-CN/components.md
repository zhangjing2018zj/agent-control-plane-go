# 组件 SDK

## 目标

组件 SDK 提供类似 LangChain 的轻量基础能力，同时保持 Go API 明确、依赖少、便于测试。

## Runnable

```go
type Runnable[Input, Output any] interface {
    Invoke(context.Context, Input) (Output, error)
}
```

可以使用 `chain.Sequence` 组合兼容的 Runnable。

## 文档加载

```go
docs, err := document.MarkdownLoader{Root: "./knowledge"}.Load(ctx)
```

Document 包含 ID、正文、来源、标题和元数据。

## 文本切分

```go
splitter := textsplitter.NewRecursiveCharacterSplitter(1000, 100)
chunks := splitter.Split(docs[0])
```

切分器保留来源元数据，并追加 chunk 编号。

## Embedding

`embedding.HashModel` 提供确定性的离线向量，适合测试和示例。

`embedding.NewOpenAICompatible` 可以连接任何 OpenAI-compatible `/embeddings` 接口。

## 向量库

`vectorstore.NewMemoryStore` 提供线程安全写入和余弦相似度检索。

## 检索

```go
retriever := retriever.KeywordRetriever{Documents: chunks}
matches, err := retriever.Retrieve(ctx, "模型路由", 5)
```

`VectorRetriever` 组合 Embedding 模型和向量库。`HybridRetriever` 使用 RRF 融合关键词与向量候选，并可以通过 `Reranker` 精排。

`KeywordReranker` 是当前确定性 Reranker；语义模型或 Cross-Encoder Reranker 可以实现同一接口。

## Prompt 模板

```go
template := prompt.New("问题：{{.question}}\n上下文：{{.context}}")
text, err := template.Format(map[string]any{
    "question": "模型路由应该如何设计？",
    "context":  retrievedContext,
})
```

模板使用 Go `text/template` 语法，缺失变量会返回错误。

## Callback

`callback.Dispatcher` 可以把执行事件转发给多个 Handler，用于 Trace、指标、评测采样和 UI 流式输出。

## 兼容性

公开包统一放在 `pkg/`。发布首个版本后遵循语义化版本；`v1.0.0` 前接口仍可能调整，但变更必须同时更新测试、中英文文档和迁移说明。
