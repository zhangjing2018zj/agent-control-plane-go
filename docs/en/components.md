# Component SDK

## Goals

The component SDK offers small, testable primitives similar in purpose to LangChain components, while keeping the Go API explicit and dependency-light.

## Runnable

```go
type Runnable[Input, Output any] interface {
    Invoke(context.Context, Input) (Output, error)
}
```

Use `chain.Sequence` to compose compatible runnables.

## Document loading

```go
docs, err := document.MarkdownLoader{Root: "./knowledge"}.Load(ctx)
```

Each document carries an ID, content, source, title, and metadata.

## Text splitting

```go
splitter := textsplitter.NewRecursiveCharacterSplitter(1000, 100)
chunks := splitter.Split(docs[0])
```

The splitter preserves source metadata and adds chunk indexes.

## Embeddings

`embedding.HashModel` provides deterministic offline vectors for examples and tests.

`embedding.NewOpenAICompatible` connects any OpenAI-compatible `/embeddings` endpoint.

## Vector store

`vectorstore.NewMemoryStore` provides thread-safe insertion and cosine similarity search.

## Retrieval

```go
retriever := retriever.KeywordRetriever{Documents: chunks}
matches, err := retriever.Retrieve(ctx, "model routing", 5)
```

`VectorRetriever` combines an embedding model with a vector store. `HybridRetriever` fuses keyword and vector candidates using reciprocal rank fusion, then optionally applies a `Reranker`.

`KeywordReranker` is the current deterministic reranker. Semantic/cross-encoder rerankers can implement the same interface.

## Prompt templates

```go
template := prompt.New("Question: {{.question}}\nContext: {{.context}}")
text, err := template.Format(map[string]any{
    "question": "How should a model router work?",
    "context":  retrievedContext,
})
```

Templates use Go `text/template` semantics and reject missing values.

## Callbacks

`callback.Dispatcher` forwards execution events to one or more handlers. It can support tracing, metrics, evaluation capture, and UI streaming.

## Compatibility

Public packages are under `pkg/`. The project follows semantic versioning after its first tagged release. Interfaces may evolve before `v1.0.0`; changes should include tests, bilingual docs, and migration notes.
