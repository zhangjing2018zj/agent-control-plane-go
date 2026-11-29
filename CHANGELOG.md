# Changelog

All notable changes will be documented in this file.

## Unreleased

### Added

- Dependabot configuration for Go modules and GitHub Actions
- CodeQL analysis workflow for pull requests, main, and a weekly schedule
- Web UI preview image in both READMEs

### Fixed

- Contributor guides now require Go 1.26

## v0.1.0 - 2026-11-29

### Added

- Runnable DeepSeek knowledge agent with tool-calling loop
- Local Markdown knowledge retrieval and document tools
- Multi-model `ChatClient` dispatch
- Public `pkg/agent`, `pkg/llm`, and `pkg/tools` packages
- Document loader, recursive text splitter, keyword retriever, prompt template, runnable chain, embedding/vector-store interfaces, and callback dispatcher
- Hash and OpenAI-compatible embedding implementations
- Thread-safe in-memory vector store with cosine similarity
- Hybrid keyword/vector retrieval with reciprocal rank fusion and keyword reranking
- Token-level SSE streaming with live tool events
- SQLite, PostgreSQL, and MySQL/MariaDB persistence
- Durable runs with checkpoints, pause, resume, cancel, and event replay
- MCP stdio client and tool adapter
- OpenAI-compatible, Ollama, Claude, and Gemini provider adapters
- API/worker process separation
- Database run leases and heartbeat renewal
- Expired-lease takeover and multi-worker dispatching
- Atomic `SKIP LOCKED` run claims for MariaDB and PostgreSQL
- Checkpoints no longer duplicate full message history
- Batched persistence of streaming events
- Redis Streams cross-node events and SSE replay
- Shared SQL vector indexes for multiple workers
- Redis-backed tenant concurrency and model rate limits
- Embedded Web UI and six deterministic scenarios
- Scenario routing, policy, trace, and alert examples
- English and Chinese architecture, component, and roadmap documentation
- MIT License, security policy, contribution guides, issue templates, and CI

### Fixed

- Agent cost and latency now use actual provider response values
- Provider state is isolated between runs
