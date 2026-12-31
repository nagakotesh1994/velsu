---
id: roadmap
title: Roadmap & Current Status
---

Velsu evolves strictly one verified phase at a time while preserving **0 external dependencies** in core `go.mod`.

## Implemented Now

### Core & Hardening (Committed at `97234ac`, CI Green with `-race`)
- **Core engine:** `velsu.New()`, `App` with timeouts & graceful shutdown, `pkg/router` (`ServeMux` wrapper, isolated nested groups, `HandleTyped[Req, Res]`, `defer` mutex unlock, `Freeze()` lifecycle).
- **Middleware & responses:** `Chain`, `RequestID`, `slog` `Logger`, `Recover` (`http.ErrAbortHandler` passthrough), spec-safe `CORS`, 1xx-safe `statusWriter`, buffered `JSON`, RFC 9457 Problem Details (`422` structured field errors), and deadline-safe SSE streaming (`NewSSE`, `StreamSSE`).
- **Validation & OpenAPI 3.1:** Recursive validator (structs, pointers, slices, arrays, maps), exact `int64`/`uint64` bounds, registration-time `CompileType`, OpenAPI `3.1.0` generator, standalone JSON Schema (`$defs`), lazy `GET /openapi.json`, and toggleable offline `GET /docs`.
- **Dual-version MCP (`pkg/mcp`):** `2025-03-26` (Streamable HTTP batches + caller-scoped `notifications/cancelled`) and stateless `2026-07-28` (`server/discover`, `_meta`, `Mcp-Method`/`Mcp-Name`, `resultType`, no `Mcp-Session-Id`). Enforces Origin allowlist (`403`), `Authenticator` (`401`), `ToolAuthorizer`, unified REST+MCP `Authorizer`, strict single-JSON parsing, exact raw IDs (`9007199254740993`), and unique tool names. Verified against official `github.com/modelcontextprotocol/go-sdk v1.9.1` in `integrations/mcpsdk/`.
- **Observability (`pkg/telemetry`):** Atomic HTTP metrics, bounded method cardinality (`OTHER`), `r.Pattern` route bucketing, Prometheus text exposition, and optional `Hook` interface.

### Database Migrations & CLI (Committed at `03c36ec`, CI Green)
- **`pkg/migrate` & `cmd/velsu`:** Zero-dep SQL/Go migration engine (`PostgresDialect`, `SQLiteDialect`, `MySQLDialect`), single-connection advisory locks, LF-normalized SHA-256 checksums, drift detection, batch/`--step` rollback, production guards, `RedactDSN`, and reusable `RunCLI`.
- **`integrations/migrate-tests`:** Isolated module passing real `modernc.org/sqlite v1.64.0` + CLI end-to-end tests, plus optional PostgreSQL tests (`pgx/v5 v5.14.1`, skipped unless `VELSU_TEST_PG_DSN` is set).

## Planned (Not Implemented Yet)

:::note Planned Features
The items below do **not** exist in the repository yet. Do not depend on them until implemented and documented.
:::

1. **Go version bump decision:** Evaluate moving `go.mod` from `go 1.24` (EOL Feb 2026) to `go 1.26` and updating `.github/workflows/ci.yml`.
2. **Unified Contract Engine & Binding (`pkg/contract`, `pkg/binding`):** Compile contracts once at registration to remove hot-path reflection and support path/query/header/cookie/JSON/multipart binding, expanded validation (`uuid`, `ip`, regex `pattern`, conditional required, cross-field rules), full OpenAPI 3.1 parity (security schemes, auto 400/413/422 responses, primitive/collection MCP object-schema wrapping), and `Fuzz*` tests.
3. **MCP Extensions & Zero-Dep AI SDK (`pkg/mcp`, `pkg/ai`, `pkg/aitest`):** Resources, URI templates, prompts, SSE progress notifications, pagination, `stdio` transport, provider-agnostic AI REST adapters, structured output, signed human-in-the-loop approvals, and fake test harnesses.
4. **App Core Subsystems (Zero-Dep Stdlib):** `pkg/config`, `pkg/tasks`, `pkg/events`, `pkg/auth` (RBAC policies/gates, rate limiter with IPv6 `/64` grouping, audit logging), `pkg/cache`, `pkg/storage`, `pkg/queue`, `pkg/workflow`, `pkg/schedule`, `pkg/notify`, `pkg/lang`, `pkg/health`.
5. **External Integration Modules (`integrations/*/go.mod`):** `db` (Postgres/MySQL/SQLite/MongoDB), `valkey`, `storage-s3`, `auth-crypto`, `realtime`, `notify-smtp`, `inertia`, `otel`.
6. **Production & v1.0 Release Gate:** Cross-framework `benchmarks/` module, Windows + Linux CI matrix (running `integrations/*` and `govulncheck`), `SECURITY.md`, `CONTRIBUTING.md`, `CHANGELOG.md`, and `v1.0.0` tag.
