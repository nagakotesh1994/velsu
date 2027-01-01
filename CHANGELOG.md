# Changelog

All notable changes to **Velsu** (`github.com/nagakotesh1994/velsu`) are documented in this file. Velsu is currently pre-release software on `main`.

## Unreleased (`v0.1.0-alpha` candidate)

### Typed routing & performance
- Added opt-in `WithParams()` for HTTP path and query fields and a separate JSON body, plus `Route` and `Resource` for explicit controller registration.
- Added a 16 KiB raw query size guard (`maxRawQueryBytes`), skipped `url.ParseQuery` when `RawQuery` is empty, and added security/edge-case tests plus `FuzzDecodeJSONReaderStrict` and `FuzzBindParams`.
- Pooled bounded JSON request/response buffers (`maxPooledBufferCap` = 64 KiB) and used single-pass `json.Unmarshal` on the permissive decode path (dropping `BenchmarkVelsuTypedJSONPost` from 39 → 27 allocs/op and 6,094 → 4,494 ns/op on the local benchmark machine).
- Pre-stripped the HTTP method from the canonical route path passed to `middleware.SetRoutePattern`.
- Validation now reuses field metadata, parsed rule names and enum choices by Go type.
- Added `velsu.Get`, `Post`, `Put`, `Patch` and `Delete` for typed functions and controller methods. They delegate to `velsu.Handle` at registration. Existing routes, options and HTTP handler methods remain compatible.
- Added [design principles](docs/DESIGN_PRINCIPLES.md), controller examples and comparative benchmarks.

### Validation, schemas and readiness
- Numeric `oneof` checks compare values using the field's numeric type. Large unsigned choices remain JSON numbers in generated schemas.
- OpenAPI and MCP schemas encode floating-point bounds as valid JSON and include map size constraints.
- Readiness rechecks startup and drain state after dependency checks. **Compatibility change** — duplicate health check names now panic during registration to prevent one result from hiding another.

### Breaking / Compatibility Changes (`H-05`)
- **Minimum Go version raised (`go 1.24` → `go 1.26`):** Root `go.mod` and `integrations/mcpsdk/go.mod` now require Go `1.26+`, matching the CI matrix (`1.26` and `1.27`). Go `1.24` reached EOL in February 2026.
- **`openapi.Schema.Minimum` / `Maximum` type (`*float64` → `*json.Number`):** Preserves exact 64-bit signed/unsigned integer bounds in generated OpenAPI 3.1 and MCP schemas without `float64` rounding (`R-02`). Callers constructing `openapi.Schema` literals manually should switch to `*json.Number`.
- **Fail-closed MCP exposure with root HTTP middleware (`SEC-01`):** Registering `WithMCPTool` on a router with root HTTP middleware (before or after registration) now panics unless the route declares either an `Authorizer` (`Authorize` / `WithAuthorizer`) or explicit `WithAllowPublicMCP()`.
- **Trusted MCP cancellation scope (`SEC-02`):** Raw `Authorization` / `Mcp-Session-Id` header hashing and anonymous fallback were removed. Cross-request `notifications/cancelled` requires `mcp.Config.CancelScope(ctx)` returning a non-empty verified binding.

### Security & Correctness
- **`SEC-03`:** Top-level literal JSON `null` rejected for all non-`Empty` REST request types (structs, scalars, pointers, slices, maps).
- **`SEC-04`:** Contradictory `MCP-Protocol-Version` header vs `_meta.protocolVersion` rejected with `-32602`.
- **`SEC-05`:** Required pointer fields emit non-nullable schemas; `WithDisallowUnknownFields()` emits `additionalProperties: false` on request schemas without mutating response schemas; non-object MCP tool requests wrap/unwrap `{"value": ...}`.
- **`SEC-06`:** `Router.Freeze()` acquires `r.mu.Lock()` before marking frozen.
- **`MIG-01` / `MIG-02` / `R-01`:** SQLite cross-process atomic `<tableName>_lock` lease table with fencing/renewal (`AcquireManagedLock` / `ErrLockLost`), atomic pre-commit tx check, per-DROP fencing in `Fresh`, single-lock `Fresh` and `Up{Seed: true}` (rejects `MaxOpenConns(1)` with `Seed`).
- **`MIG-03`:** SQLite/MySQL `DropAllObjects` read/restore prior FK setting with `context.WithoutCancel` + 5s timeout, verify read-back state, return `ErrForeignKeyRestoreFailed`, and discard physical connections via `driver.ErrBadConn` on FK restore or advisory-unlock failure.
- **`MIG-04` / `R-03`:** Strictly read-only `DryRun` for `Up` and `Rollback` (no lock table created); only dialect-specific missing-table errors (`no such table`, SQLSTATE `42P01`, MySQL `1146`) yield empty history.
- **`MIG-05.01` / `02` / `07`:** Schema/DB-scoped PostgreSQL (`current_database()`, `current_schema()`, `table`) and MySQL (`DATABASE()`, `table`) advisory locks with unlock return-value verification; Postgres empty `search_path` fail-closed + materialized view drop; multi-format `RedactDSN` (URL, URL query params, MySQL `user:pass@tcp(...)`, libpq KV/quoted).
- **`SECURITY.md` & Fuzz Tests:** Added responsible disclosure policy, threat model, `FuzzValidateRPCID`, `FuzzDecodeSingleJSON`, `FuzzSplitStatements`, and `FuzzRedactDSN`.

### Observability & Health
- **`OBS-01`–`04` & `R-04`:** Shared `middleware.WithRouteScope` surviving `r.WithContext` clones, optional `RouteMatchHook`, panic-order-independent accounting (including `http.ErrAbortHandler`), bounded MCP tool outcome metrics (`mcp.Config.Observer`), and `"internal"` default outcome so panics never record `"ok"`.
- **`OBS-05` / `OBS-09` / `OBS-10` / `OBS-11`:** Fixed-bucket HTTP latency histogram (`velsu_http_request_duration_seconds`), `velsu_http_response_bytes_total`, bounded route series cap (`SetMaxRouteSeries`, default `500`), safe hook panic recovery, and stdlib `database/sql` pool metrics (`RegisterDBStats`).
- **`pkg/health` (`OBS-06`, `H-02`, `H-03`):** Zero-dep `/livez`, `/startupz`, and `/readyz` probes with cooperative deadline enforcement (elapsed timeouts marked unhealthy even if callback returned `nil`), drain transitions, panic recovery, and secret-safe JSON responses and log reason classifications.

### CI & Live Database Testing
- GitHub Actions runs Go `1.26` & `1.27` with least-privilege `permissions: contents: read`, root zero-dependency check (`go list -deps -test -f '{{if not .Standard}}...'`), `cache: false` on root (no `go.sum`), pinned `govulncheck@v1.11.0`, `integrations/mcpsdk`, and `integrations/migrate-tests` with live `postgres:16`, `mysql:8.0`, and SQLite.
