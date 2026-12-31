# ALL_PHASES_ROADMAP.md — Velsu Framework Roadmap

Core `go.mod` must remain strictly **zero-dependency** (Go standard library only). External drivers, SDKs, and heavy integrations always live in separate Go modules under `integrations/` or `benchmarks/`.

---

## Completed Work

### Core Framework Foundations (Commits `c6a6cbc` & `fc7210a`)
- [x] **Core Engine (`velsu`, `pkg/router`, `pkg/middleware`, `pkg/response`):** `velsu.New()`, `App` with timeouts & graceful shutdown, `*http.ServeMux` wrapper, isolated nested groups, `HandleTyped[Req, Res]`, `Chain`, `RequestID`, `slog` `Logger`, `Recover`, spec-safe `CORS`, buffered `JSON`, RFC 9457 Problem Details (`422` `FieldError`), and SSE streaming (`SSEWriter`, `StreamSSE`).
- [x] **Validation & Auto OpenAPI 3.1 (`pkg/validate`, `pkg/openapi`):** Zero-dep struct-tag validator, OpenAPI `3.1.0` generator, standalone JSON Schema (`$defs`), lazy `GET /openapi.json`, and toggleable offline `GET /docs`.
- [x] **Observability & Open-Source Polish (`pkg/telemetry`, CI, License):** Atomic HTTP metrics, Prometheus text exposition, `Hook` interface, router benchmarks vs raw `net/http`, verbatim Apache 2.0 `LICENSE`, GitHub repo (`github.com/nagakotesh1994/velsu`), and Ubuntu GitHub Actions CI (`go vet`, `go test -race -cover`, `go build`).

### Phase 1: Security Audit Remediation (`V-001`–`V-012`) & Dual-Version MCP (Commit `97234ac` — Verified Green with `-race` in CI Run `52929598334`)
- [x] **V-001:** Unified transport-independent `Authorizer` (`r.Authorize`, `WithAuthorizer`) enforced identically on REST and MCP; `WithMCPTool` panics on non-root groups with opaque raw HTTP middleware; added `mcp.Config.ToolAuthorizer`.
- [x] **V-002:** Mandatory MCP `Origin` allowlist validation (`403`) + `RequireOrigin` + transport `Authenticator` (`401`).
- [x] **V-003:** Recursive validation for structs, pointers, slices, arrays, and maps (sorted keys) + explicit `null`/nil body rejection.
- [x] **V-004:** Telemetry HTTP method normalization (unknown methods collapsed to `OTHER`).
- [x] **V-005:** `defer r.mu.Unlock()` on route registration + explicit `Freeze()`/`IsFrozen()` lifecycle.
- [x] **V-006:** Strict single-JSON full-body MCP parsing with body size cap (`413`) and trailing-data rejection (`-32700`).
- [x] **V-007:** Duplicate MCP tool-name rejection at registration and in `mcp.ValidateTools`.
- [x] **V-008:** Buffer JSON response encoding before writing headers; sanitized RFC 9457 `500` on encode error.
- [x] **V-009:** Exact `int64`/`uint64` `min`/`max` comparisons (no `float64` precision loss).
- [x] **V-010:** Registration-time `validate.CompileType` rejecting incompatible/malformed tags.
- [x] **V-011:** Deterministic freeze-on-serve / freeze-on-build across REST, OpenAPI, and MCP.
- [x] **V-012:** HTTP 1xx informational passthrough (except `101`) in response wrappers, `velsu.WithWriteTimeout(0)`, and automatic write-deadline clearing in `response.NewSSE`.
- [x] **Dual-Version MCP Engine (`pkg/mcp`):** Exact raw JSON-RPC 2.0 ID validation/preservation (`9007199254740993`), `2025-03-26` batch arrays + caller-scoped `notifications/cancelled`, stateless `2026-07-28` (`server/discover`, `_meta`, `Mcp-Method`/`Mcp-Name`, `resultType`, no `Mcp-Session-Id`), and self-audit write-error logging fixes.
- [x] **MCP SDK Interop (`integrations/mcpsdk`):** Isolated Go module passing against official `github.com/modelcontextprotocol/go-sdk v1.9.1`.

### Database Migrations & CLI (Commit `03c36ec` — Verified Green with `-race` in CI Run `52933580251`)
- [x] **`pkg/migrate`:** Zero-dep SQL/Go migration engine (`PostgresDialect`, `SQLiteDialect`, `MySQLDialect`), strict identifier & slug validation, LF-normalized SHA-256 checksums & drift detection, dedicated `*sql.Conn` advisory locks with `defer` + `errors.Join`, `DryRun`, `Seed` hook, `Fresh` production guards, quote/comment/`$$...$$`-aware `SplitStatements`, reusable `RunCLI`, and `RedactDSN`.
- [x] **`cmd/velsu` & `examples/migrations`:** Standalone zero-dep CLI (`make:migration`, `version`, `help`) and `embed.FS` + `migrate.RunCLI` wiring example.
- [x] **`integrations/migrate-tests`:** Isolated module passing real pure-Go SQLite (`modernc.org/sqlite v1.64.0`) + CLI tests, plus optional real PostgreSQL suite (`pgx/v5 v5.14.1`, skipped when `VELSU_TEST_PG_DSN` is unset).
- [x] **Docs:** Created `docs/MIGRATIONS.md` and `integrations/migrate-tests/README.md`.

---

## Upcoming Phases (Pending Approval — One Phase at a Time)
- [ ] **Go Version Decision:** Confirm bumping core `go.mod` from `go 1.24` (EOL Feb 2026) to `go 1.26` and updating `.github/workflows/ci.yml`.
- [ ] **Unified Contract Engine, Binding & Full OpenAPI 3.1 (`pkg/contract`, `pkg/binding`):** Compile typed contracts once at registration to drive path/query/header/cookie/JSON/multipart binding, expanded validation (regex, UUID, IP, cross-field, conditional required), full OpenAPI 3.1 parity (security schemes, 400/413/422 auto-docs, nullable/required drift fixes), MCP object-schema wrapping for primitives/collections, and `Fuzz*` tests.
- [ ] **MCP Extensions & Zero-Dep AI SDK (`pkg/mcp`, `pkg/ai`, `pkg/aitest`):** Resources, URI templates, prompts, SSE progress notifications, pagination, stdio transport, provider-agnostic AI REST adapters, structured output, signed human-in-the-loop approvals, and fake test harnesses.
- [ ] **Laravel-Class App Core (Zero-Dep Stdlib):** `pkg/config` (`.env` + strict validation), `pkg/tasks` (structured concurrency + post-response background work), `pkg/events`, `pkg/auth` (guards, RBAC policies/gates, rate limiter with IPv6 `/64` grouping, audit logs), `pkg/cache`, `pkg/storage`, `pkg/queue`, `pkg/workflow`, `pkg/schedule`, `pkg/notify`, `pkg/lang`, `pkg/health`.
- [ ] **Official Heavy-App Integration Modules (`integrations/*/go.mod`):** `db` (Postgres/MySQL/SQLite/MongoDB), `valkey`, `storage-s3`, `auth-crypto` (Argon2/OAuth2/2FA/Passkeys), `realtime` (WebSockets), `notify-smtp`, `inertia`, `otel`.
- [ ] **DX, Benchmarks & v1.0 Release Gate:** Expand `cmd/velsu` generators, cross-framework `benchmarks/` module (including pprof optimizations and leak checks), Windows + Linux CI matrix running `integrations/*` and `govulncheck`, `SECURITY.md`, `CONTRIBUTING.md`, `CHANGELOG.md`, and `v1.0.0` release checklist.
