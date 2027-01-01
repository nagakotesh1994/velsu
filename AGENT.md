# AGENT.md — Velsu Go Web Framework

> **Project:** `Velsu` (`github.com/nagakotesh1994/velsu`) — a standalone, zero-dependency, developer-first, type-safe Go API framework built on the standard `net/http` library.
> **Origin:** Named after Lord Kartikeya's divine *Shakti Vel* spear—symbolizing focus, speed, and depth of knowledge.
> **Status:** Core Phases 1–4, Security Hardening (`V-001`–`V-012`), Phase A P0 closure (`SEC-01`/`02`, `MIG-01`–`03`), Phase B core fixes (`SEC-03`–`06`, `MIG-04`, `MIG-05.01`/`02`/`07`), Phase C core telemetry fixes (`OBS-01`–`04`), dual-version MCP (`2025-03-26` + stateless `2026-07-28`), and `pkg/migrate` + `cmd/velsu` CLI are implemented. Core `go.mod` has **0 external dependencies**. CI runs Go `1.26` and `1.27` with `-race` across core and `integrations/*`.

## Design direction

Read [Velsu design principles](docs/DESIGN_PRINCIPLES.md) before proposing APIs. Optimize for people writing Go by hand. Keep AI and MCP optional, favor explicit typed functions and method values, and measure hot-path changes against existing behavior. Include working examples and failure-path tests.

## 1. Non-Negotiable Architecture Rules
- **Zero-Dependency Core:** Root `go.mod` uses ONLY the Go standard library (`net/http`, `database/sql`, `io/fs`, `embed`, `encoding/json`, `log/slog`, `reflect`, `crypto/rand`, `crypto/sha256`, `flag`). Never add third-party packages to root `go.mod`.
- **Isolated Integrations:** All third-party drivers, SDK interop tests, and heavy adapters live in separate Go modules under `integrations/*/go.mod` (currently `integrations/mcpsdk` and `integrations/migrate-tests`).
- **Framework Only:** Keep this repository strictly for the reusable `velsu` framework, CLI (`cmd/velsu`), and minimal runnable examples (`examples/`). Do **not** add application-specific business logic, frontend monorepos, or Dockerfiles.
- **No Shortcuts / No Silent Errors:** Never leave `// TODO` stubs in critical paths, never swallow errors (`_ = err`), never leak internal error details or DSN passwords to clients/logs, and always write failure-path regression tests.
- **Consistent Module Path:** `github.com/nagakotesh1994/velsu` (`go 1.26` minimum; CI runs Go `1.26` and `1.27` with `-race`, zero-dep check, live Postgres/MySQL/SQLite, and `govulncheck`).

## 2. Current Package Map
- **Core (0 external deps):** `velsu` (root), `pkg/router`, `pkg/middleware`, `pkg/response`, `pkg/validate`, `pkg/openapi`, `pkg/mcp`, `pkg/telemetry`, `pkg/health`, `pkg/migrate`, `cmd/velsu`
- **Examples:** `examples/basic`, `examples/migrations`
- **Isolated Integration Test Modules (separate `go.mod`):**
  - `integrations/mcpsdk` — official `github.com/modelcontextprotocol/go-sdk v1.9.1` interop tests
  - `integrations/migrate-tests` — real `modernc.org/sqlite v1.64.0` + optional live `github.com/jackc/pgx/v5 v5.14.1` (PostgreSQL) and `github.com/go-sql-driver/mysql v1.11.0` (MySQL) migration tests

## 3. Security & Correctness Guarantees (Already Enforced)
- **Unified REST & MCP Authorization (`V-001`, `SEC-01`):** `Authorizer` policies (`r.Authorize(...)`, `WithAuthorizer(...)`) execute identically on REST and MCP before decoding/invoking handlers. Registering `WithMCPTool` on a non-root group with opaque raw HTTP middleware panics loudly; when root HTTP middleware is registered (before or after route registration), MCP tools must declare either an `Authorizer` or explicit `WithAllowPublicMCP()`.
- **MCP Transport Security (`V-002`, `V-006`, `V-007`, `SEC-02`, `SEC-04`, `SEC-05`):** Mandatory `Origin` allowlist validation (`403`), optional `Authenticator` (`401`), `ToolAuthorizer`, and `Observer` (`*telemetry.Collector`), strict single-JSON full-body parsing (`413` + trailing-data rejection), duplicate tool-name rejection, conflicting header vs `_meta.protocolVersion` rejection (`-32602`), non-object `inputSchema` wrapping (`{"value": ...}`), exact raw JSON-RPC ID preservation (`9007199254740993`), and trusted `CancelScope`-only `notifications/cancelled` (no raw header hashing or anonymous fallback), duplicate active ID rejection (`-32600`), bounded TTL (`4096` / `10m`), and monotonic generation-checked cleanup.
- **Route Freezing & Mutex Safety (`V-005`, `V-011`, `SEC-06`):** `defer r.mu.Unlock()` prevents deadlock after recovered duplicate-route panics. `Freeze()` acquires `r.mu.Lock()` before setting the frozen flag on `ServeHTTP`, `App.Serve`, first `/openapi.json` build, and first `/mcp` request so REST, OpenAPI, and MCP never drift.
- **Validation, Schema & Encoding (`V-003`, `V-008`, `V-009`, `V-010`, `SEC-03`, `SEC-05`):** Recursive validation across structs, pointers, slices, arrays, and maps (sorted keys); exact `int64`/`uint64` bounds; registration-time `CompileType` check; top-level literal `null`/nil rejection across structs, scalars, pointers, slices, and maps; non-nullable OpenAPI schema for `required` pointer fields; `additionalProperties: false` for `WithDisallowUnknownFields` without mutating response schemas; encode-before-header HTTP `500` RFC 9457 fallback.
- **Telemetry & Response Wrappers (`V-004`, `V-012`, `OBS-01`–`04`):** Unknown HTTP methods collapse to `"OTHER"`; shared `middleware.WithRouteScope` preserves canonical route templates across `r.WithContext` clones and optional `RouteMatchHook`; panic-order-independent finalization (including `http.ErrAbortHandler`); bounded MCP tool outcome metrics (`velsu_mcp_tool_calls_total`, `unknown` fallback); HTTP 1xx interim passthrough (except `101`); `velsu.WithWriteTimeout(0)` and `response.NewSSE` clear write deadlines via `http.ResponseController`.
- **Migrations (`pkg/migrate`, `MIG-01`–`04`, `MIG-05.01`/`02`/`07`):** Strict identifier regex (`^[a-zA-Z_][a-zA-Z0-9_]*$`), schema/DB-scoped PostgreSQL (`current_database()`, `current_schema()`, `table`) and MySQL (`DATABASE()`, `table`) advisory locks with unlock return-value verification, SQLite atomic cross-process lease table with fencing/renewal (`AcquireManagedLock`/`ErrLockLost`) and tx-commit verification, single-lock `Fresh` (drop + rebuild + seed; rejects `MaxOpenConns(1)` with `Seed`), verified FK restore with `driver.ErrBadConn` discard (`ErrForeignKeyRestoreFailed`), empty `search_path` fail-closed + materialized view drop on Postgres, strict dry-run missing-table error check, LF-normalized SHA-256 checksums, drift detection, production `--force` / `--allow-destructive` guards, and multi-format `RedactDSN` (URL, URL query params, MySQL `user:pass@tcp(...)`, libpq KV/quoted).

## 4. Verification Commands
```bash
# Core module (0 external deps)
go list -m all
go list -deps -test -f '{{if not .Standard}}{{.ImportPath}}{{end}}' ./...
go vet ./...
go test -race -cover ./...   # use `go test -cover ./...` on Windows without GCC
go build ./...

# Isolated integration test modules
(cd integrations/mcpsdk && go vet ./... && go test -race -v ./...)
(cd integrations/migrate-tests && go vet ./... && go test -race -v -cover ./...)
```
