# Contributing

[简体中文](CONTRIBUTING.zh-CN.md)

## Before you start

- Use Go 1.24 or newer.
- Do not commit real API keys or local configuration.
- Open an issue before large public API changes.
- Keep the project dependency-light unless a dependency has a clear long-term value.

## Development checks

```bash
go fmt ./...
go vet ./...
go test -race ./...
go build ./cmd/agent-control-plane
```

## Pull requests

Please include:

- the user-visible behavior being changed
- tests for new behavior
- security implications
- compatibility impact for public packages under `pkg/`
- English and Chinese documentation updates when user-facing APIs change

## Code style

- Prefer standard library solutions.
- Keep interfaces small.
- Return actionable errors.
- Preserve `context.Context` through I/O boundaries.
- Bound input sizes, loop counts, and memory usage.
- Avoid hidden global state.

## Security

Follow [SECURITY.md](SECURITY.md). Do not include credentials in issues, tests, screenshots, or logs.
