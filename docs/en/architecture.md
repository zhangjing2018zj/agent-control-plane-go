# Architecture

## Layers

```text
Access layer
  Web UI / HTTP API / CLI

Agent layer
  Runner / tool registry / bounded loop / history validation

Model layer
  ChatClient / MultiClient / provider adapters

Context layer
  Markdown loader / splitter / retriever / prompt templates

Control plane
  model routing / data class / budget / permissions / traces / alerts

Operations
  structured logs / request IDs / timeouts / graceful shutdown
```

## Agent request lifecycle

```text
user message
  -> inject server-owned system prompt
  -> load allowed conversation history
  -> call selected model
  -> parse tool calls
  -> authorize and execute registered tools
  -> append tool results
  -> repeat until final answer or max steps
```

The loop is bounded by `agent.max_steps` and an end-to-end timeout.

## Multi-model dispatch

`llm.MultiClient` maps a logical model ID to a provider-specific `ChatClient`. The agent and tools depend only on the common chat protocol.

Provider adapters should:

- translate messages and tools
- validate structured responses
- classify retryable errors
- report usage and latency
- hide credentials from logs

## Knowledge retrieval

The current implementation:

- loads local Markdown documents
- splits documents recursively
- creates deterministic local hash embeddings
- stores vectors in a thread-safe memory store
- runs keyword and vector retrieval
- fuses rankings with reciprocal rank fusion
- reranks with keyword relevance

An OpenAI-compatible embedding implementation is available for semantic models. The next RAG stage should add persistent vector storage, external embedding configuration, hybrid scoring calibration, and a retrieval evaluation dataset.

## Streaming

`POST /api/agent/stream` emits Server-Sent Events for model deltas, tool execution, usage, completion, and errors.

## Security

- Tool execution is separate from model intent.
- Built-in agent tools are read-only.
- External content is untrusted data.
- API keys are loaded from ignored local configuration.
- Server-owned system prompts cannot be replaced through request history.
- Request and tool-result sizes are bounded.

## Observability

Current traces capture model calls, tool calls, arguments, results, duration, and usage. Planned integrations include OpenTelemetry, durable trace storage, and evaluation registries.

## Multi-node execution

```text
API nodes -> create run
Worker nodes -> acquire lease -> execute -> checkpoint
MariaDB / PostgreSQL -> source of truth
```

Workers renew database leases with heartbeats. If a process dies, its lease expires and another worker resumes from the latest checkpoint. Events are persisted and can be replayed by sequence.

Runs are claimed atomically with `FOR UPDATE SKIP LOCKED` on MariaDB and PostgreSQL. Checkpoints keep execution cursors rather than duplicating full message history, and streaming events are written in transactions as batches.

Redis Streams distribute events across nodes while database events remain the durable replay source. Knowledge vectors use a shared SQL table, and Redis enforces tenant concurrency and model request limits.
