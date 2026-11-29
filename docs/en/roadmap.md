# Roadmap

## v0.2 Component SDK

- [x] Public `pkg/llm` and `pkg/agent`
- [x] Markdown document loader
- [x] Recursive text splitter
- [x] Keyword retriever
- [x] Prompt template
- [x] `Runnable` and `Sequence`
- [x] Embedding and vector-store interfaces
- [x] Callback dispatcher
- [ ] Bilingual documentation completeness review

## v0.3 Durable Agent

- [x] SQLite session store
- [x] Per-node checkpoints
- [x] Resume and cancellation
- [x] Server-Sent Events
- [ ] Human approval interrupts
- [ ] Per-task token and cost budgets

## v0.4 RAG

- [x] Configurable document loaders
- [x] Hash and OpenAI-compatible embedding implementations
- [x] In-memory vector store
- [x] Persistent vector stores
- [x] Hybrid retrieval
- [x] Reranker interface and keyword reranker
- [ ] Retrieval evaluation dataset

## v0.5 Integrations

- [x] OpenAI-compatible provider family (SDK)
- [x] Ollama adapter (SDK)
- [x] MCP client (SDK)
- [ ] OpenTelemetry
- [ ] Nacos configuration source
- [ ] PostgreSQL trace storage

SDK adapters are not enabled in the default executable. The current CLI startup path supports `simulated` and `deepseek` only.

## v0.6 Workflow Graph

- [ ] Nodes, edges, and conditional routes
- [ ] Parallel branches
- [ ] Subgraphs and subagents
- [x] Durable execution
- [ ] Graph visualization

## Before v1.0

- Stable public interfaces
- Authentication and multi-tenancy
- Compatibility and deprecation policy
- Performance benchmarks
- Security review
- Release automation and signed binaries
