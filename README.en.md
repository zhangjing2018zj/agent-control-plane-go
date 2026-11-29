# Agent Control Plane

English | [简体中文](README.md)

> Project status: **Alpha**. The agent loop, DeepSeek provider, and local knowledge agent are usable. Public SDK packages are evolving.

Agent Control Plane is a Go-native agent harness and component toolkit. It combines a runnable knowledge agent with governed model routing, tool execution, tracing, and alerts.

![Agent Control Plane Web UI](./docs/assets/webui.png)

## Why this project

- Go-native, single-binary deployment
- Reusable LangChain-style primitives without a heavy framework
- Multi-model dispatch through a common chat protocol
- DeepSeek and OpenAI-compatible provider support
- Local Markdown knowledge search with source paths
- Hash and OpenAI-compatible embeddings
- In-memory vector search, hybrid retrieval, and reranking
- Token-level SSE streaming with live tool events
- SQLite, PostgreSQL, and MySQL/MariaDB persistence
- Sessions, checkpoints, pause/resume/cancel, and event replay
- MCP stdio tool discovery and invocation (SDK adapter)
- OpenAI-compatible, Ollama, Claude, and Gemini adapters (SDK adapters)
- Separate API and worker roles for multi-node deployment
- Database-backed run leases, worker heartbeats, and crash takeover
- Redis Streams cross-node events and SSE replay
- Shared SQL vector indexes
- Redis tenant concurrency and model rate limits
- Tool calls, bounded agent loops, and traceable outputs
- Security-first control plane scenarios
- Chinese and English documentation

## Quick start

Requirements: Go 1.26 or newer.

> **Implementation scope**: The default executable supports `simulated` and `deepseek` providers. MCP and the other model adapters are public SDK packages with tests, but they are not wired into CLI configuration, startup assembly, or the default agent tool registry. SQLite, PostgreSQL, MySQL/MariaDB, and Redis integrations use third-party Go drivers.

```bash
go run ./cmd/agent-control-plane -addr 127.0.0.1:8766
```

Open:

```text
http://127.0.0.1:8766
```

Run every deterministic scenario:

```bash
go run ./cmd/agent-control-plane -once
```

## DeepSeek knowledge agent

Create a local configuration:

```bash
cp config/deepseek.example.json config/deepseek.local.json
```

Set your API key and knowledge directory:

```json
{
  "version": 1,
  "provider": "deepseek",
  "deepseek": {
    "base_url": "https://api.deepseek.com",
    "model": "deepseek-chat",
    "api_key": "YOUR_API_KEY",
    "timeout_seconds": 30
  },
  "agent": {
    "knowledge_dir": "/path/to/AgentGuide",
    "max_steps": 6,
    "timeout_seconds": 120
  }
}
```

Start the live agent:

```bash
go run ./cmd/agent-control-plane \
  -config ./config/deepseek.local.json \
  -persistence-config ./config/mysql.local.json \
  -addr 127.0.0.1:8767
```

`config/*.local.json` is ignored by Git. Never commit a real API key.

### Multi-node workers

Run API nodes without executing agent work:

```bash
./agent-control-plane \
  -role api \
  -config ./config/deepseek.local.json \
  -persistence-config ./config/mysql.local.json \
  -redis-config ./config/redis.local.json \
  -addr 0.0.0.0:8767
```

Run one or more workers:

```bash
./agent-control-plane \
  -role worker \
  -worker-id worker-1 \
  -worker-concurrency 4 \
  -lease-seconds 30 \
  -tenant-max-runs 5 \
  -model-rate-limit 60 \
  -config ./config/deepseek.local.json \
  -persistence-config ./config/mysql.local.json \
  -redis-config ./config/redis.local.json
```

Workers renew leases with heartbeats. If one worker crashes, its lease expires and another worker resumes the run from the latest checkpoint.

Tenants are selected with `tenant_id` or `X-Tenant-ID`. Redis enforces concurrency and model limits. Redis Streams distribute events, while the database event table provides replay.

MariaDB and PostgreSQL use `FOR UPDATE SKIP LOCKED` for atomic run claims.

### Persistence write amplification

- Checkpoints store execution cursors and statuses instead of duplicating full message history
- Messages are stored once in `agent_messages`
- Streaming events are buffered and inserted in batches
- Critical tool and completion events flush immediately

## Components

Public SDK packages currently include:

- `pkg/llm`: chat protocol, tool calls, `ChatClient`, and `MultiClient`
- `pkg/agent`: agent runner and tool registry
- `pkg/tools`: built-in knowledge tools
- `pkg/components/document`: document model and Markdown loader
- `pkg/components/textsplitter`: recursive text splitting
- `pkg/components/retriever`: retrieval interface and keyword retriever
- `pkg/components/prompt`: prompt templates
- `pkg/components/chain`: `Runnable` and `Sequence`
- `pkg/components/embedding`: hash and OpenAI-compatible embedding implementations
- `pkg/components/vectorstore`: thread-safe in-memory vector store
- `pkg/components/retriever`: keyword, vector, hybrid retrieval, and reranking
- `pkg/components/callback`: callback dispatcher
- `pkg/persistence`: SQL session, run, checkpoint, event, and approval store
- `pkg/runtime`: durable runner with pause and resume
- `pkg/mcp`: MCP stdio client and tool adapter
- `pkg/providers/*`: OpenAI-compatible, Ollama, Claude, and Gemini adapters

See [Component SDK](docs/en/components.md).

## Architecture

```text
Web UI / HTTP API
        |
Agent Runner + Tool Registry
        |
ChatClient / MultiClient
        |
DeepSeek or another provider
        |
Markdown knowledge base and tools
```

The control-plane side also contains capability routing, data classification, budget checks, permission decisions, traces, and alerts.

See [Architecture](docs/en/architecture.md).

## Testing

```bash
go fmt ./...
go vet ./...
go test -race ./...
go build ./cmd/agent-control-plane
```

## Documentation

- [Documentation index](docs/README.md)
- [Architecture](docs/en/architecture.md)
- [Component SDK](docs/en/components.md)
- [Roadmap](docs/en/roadmap.md)
- [中文架构说明](docs/zh-CN/architecture.md)
- [中文组件文档](docs/zh-CN/components.md)
- [中文路线图](docs/zh-CN/roadmap.md)

## Project status and scope

- The deterministic control-plane tools are simulations.
- The live knowledge agent uses real model calls when configured.
- Built-in tools are read-only.
- Authentication and multi-tenancy are planned.
- Durable sessions, SSE streaming, event replay, and local hybrid retrieval are implemented.
- MCP, Ollama, Claude, and Gemini are SDK adapters; the default executable currently wires only DeepSeek.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) and [SECURITY.md](SECURITY.md).

## License

MIT
