# AGENT.md — Velsu Go Web Framework

> **Project:** `Velsu` (`github.com/nagakotesh1994/velsu`) — a standalone, zero-dependency, AI-native, type-safe Go API framework built on the standard `net/http` library.
> **Origin:** Named after Lord Kartikeya's divine *Shakti Vel* spear—symbolizing focus, speed, and depth of knowledge.
> **Status:** Core Phases 1–4, Security Hardening (`V-001`–`V-012`), dual-version MCP (`2025-03-26` + stateless `2026-07-28`), and Laravel-inspired `pkg/migrate` + `cmd/velsu` CLI are implemented. Core `go.mod` has **0 external dependencies**.

## 1. Non-Negotiable Architecture Rules
- **Zero-Dependency Core:** Root `go.mod` uses ONLY the Go standard library (`net/http`, `database/sql`, `io/fs`, `embed`, `encoding/json`, `log/slog`, `reflect`, `crypto/rand`, `crypto/sha256`, `flag`). Never add third-party packages to root `go.mod`.
- **Isolated Integrations:** All third-party drivers, SDK interop tests, and heavy adapters live in separate Go modules under `integrations/*/go.mod` (currently `integrations/mcpsdk` and `integrations/migrate-tests`).
- **Framework Only:** Keep this repository strictly for the reusable `velsu` framework, CLI (`cmd/velsu`), and minimal runnable examples (`examples/`). Do **not** add application-specific business logic, frontend monorepos, or Dockerfiles.
- **No Shortcuts / No Silent Errors:** Never leave `// TODO` stubs in critical paths, never swallow errors (`_ = err`), never leak internal error details or DSN passwords to clients/logs, and always write failure-path regression tests.
- **Consistent Module Path:** `github.com/nagakotesh1994/velsu` (`go 1.24` currently; EOL Feb 2026 — bump to `go 1.26` only after explicit sign-off).

## 2. Current Package Map
- **Core (0 external deps):** `velsu` (root), `pkg/router`, `pkg/middleware`, `pkg/response`, `pkg/validate`, `pkg/openapi`, `pkg/mcp`, `pkg/telemetry`, `pkg/migrate`, `cmd/velsu`
- **Examples:** `examples/basic`, `examples/migrations`
- **Isolated Integration Test Modules (separate `go.mod`):**
  - `integrations/mcpsdk` — official `github.com/modelcontextprotocol/go-sdk v1.9.1` interop tests
  - `integrations/migrate-tests` — real `modernc.org/sqlite v1.64.0` + optional `github.com/jackc/pgx/v5 v5.14.1` migration tests

## 3. Security & Correctness Guarantees (Already Enforced)
- **Unified REST & MCP Authorization (`V-001`):** `Authorizer` policies (`r.Authorize(...)`, `WithAuthorizer(...)`) execute identically on REST and MCP before decoding/invoking handlers. Registering `WithMCPTool` on a non-root group with opaque raw HTTP middleware panics loudly.
- **MCP Transport Security (`V-002`, `V-006`, `V-007`):** Mandatory `Origin` allowlist validation (`403`), optional `Authenticator` (`401`) and `ToolAuthorizer`, strict single-JSON full-body parsing (`io.LimitReader` + trailing-data rejection), duplicate tool-name rejection, exact raw JSON-RPC ID preservation (`9007199254740993`), and caller-scoped `notifications/cancelled` isolation (`SHA-256` of `Authorization`/`Mcp-Session-Id` or `CancelScope`).
- **Route Freezing & Mutex Safety (`V-005`, `V-011`):** `defer r.mu.Unlock()` prevents deadlock after recovered duplicate-route panics. `Freeze()` locks the router on `ServeHTTP`, `App.Serve`, first `/openapi.json` build, and first `/mcp` request so REST, OpenAPI, and MCP never drift.
- **Validation & Encoding (`V-003`, `V-008`, `V-009`, `V-010`):** Recursive validation across structs, pointers, slices, arrays, and maps (sorted keys); exact `int64`/`uint64` bounds (no `float64` rounding); registration-time `CompileType` tag compatibility check; `null`/nil body rejection; encode-before-header HTTP `500` RFC 9457 fallback.
- **Telemetry & Response Wrappers (`V-004`, `V-012`):** Unknown HTTP methods collapse to `"OTHER"`; HTTP 1xx interim statuses (except `101`) pass through without latching final status; `velsu.WithWriteTimeout(0)` and `response.NewSSE` clear write deadlines via `http.ResponseController`.
- **Migrations (`pkg/migrate`):** Strict identifier regex (`^[a-zA-Z_][a-zA-Z0-9_]*$`), single-`*sql.Conn` advisory locks with `defer` + `errors.Join`, LF-normalized SHA-256 checksums, drift detection, production `--force` / `--allow-destructive` guards, and `RedactDSN`.

## 4. Verification Commands
```bash
# Core module (0 external deps)
go vet ./...
go test -race -cover ./...   # use `go test -cover ./...` on Windows without GCC
go build ./...

# Isolated integration test modules
(cd integrations/mcpsdk && go test -v ./...)
(cd integrations/migrate-tests && go vet ./... && go test -v -cover ./...)
```
