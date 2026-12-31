# ARCHITECTURE.md — Velsu System Design

## 1. Repository Layout
```text
velsu/
├── AGENT.md                  # AI agent instructions & architecture invariants
├── README.md                 # Public overview, quickstart, packages, benchmarks
├── LICENSE                   # Verbatim Apache License 2.0
├── go.mod                    # github.com/nagakotesh1994/velsu (go 1.26, 0 external deps)
├── velsu.go                  # Root API (New, App, Handle, Run, Serve, options)
├── velsu_test.go             # End-to-end, write timeout, & graceful shutdown tests
├── cmd/
│   └── velsu/                # Standalone zero-dep CLI (make:migration, version, help)
├── pkg/
│   ├── router/               # net/http.ServeMux wrapper, groups, Authorizer, Freeze, HandleTyped
│   ├── middleware/           # Chain, RequestID, Logger (slog), Recover, CORS (1xx-safe statusWriter)
│   ├── response/             # Buffered JSON, RFC 9457 Problem Details, SSE streaming (deadline-safe)
│   ├── validate/             # Recursive struct/slice/map validator, exact int bounds, CompileType
│   ├── openapi/              # OpenAPI 3.1 generator, standalone JSON Schema ($defs), /openapi.json & /docs
│   ├── mcp/                  # Dual-version MCP (2025-03-26 + stateless 2026-07-28), Origin/auth, cancel registry
│   ├── telemetry/            # HTTP histograms, MCP outcomes, DB pool metrics and hooks
│   ├── health/                # Liveness, readiness, startup and drain transitions
│   └── migrate/              # Zero-dep SQL/Go migrations (postgres, sqlite, mysql) & reusable RunCLI
├── integrations/             # Separate Go modules (external deps kept out of core)
│   ├── mcpsdk/               # Official github.com/modelcontextprotocol/go-sdk v1.9.1 interop tests
│   └── migrate-tests/        # Real modernc.org/sqlite + optional pgx/v5 (Postgres) & go-sql-driver/mysql (MySQL) tests
├── examples/
│   ├── basic/                # REST + validation + OpenAPI 3.1 + MCP + SSE demo
│   └── migrations/           # embed.FS + migrate.RunCLI wiring example
├── docs/
│   ├── ARCHITECTURE.md       # This document
│   ├── ALL_PHASES_ROADMAP.md # Complete roadmap & honest status
│   └── MIGRATIONS.md         # Copy-paste Postgres/SQLite/MySQL migration guide
└── .github/workflows/ci.yml  # Ubuntu CI (Go 1.26 & 1.27): zero-dep check, vet, -race, build, integrations/*
```

## 2. Core Design Principles
1. **Standard Library First:** `velsu.New()` builds directly on `net/http.ServeMux` (method + path patterns) for longevity, zero dependency risk, and near-stdlib routing speed.
2. **Typed Handler Ergonomics:**
   ```go
   app := velsu.New()
   api := app.Group("/api/v1")
   api.Authorize(requireMember) // Enforced identically on REST and MCP

   velsu.Handle(api, "POST /items", func(ctx context.Context, req CreateItemReq) (CreateItemRes, error) {
       return CreateItemRes{ID: "123", Name: req.Name}, nil
   },
       velsu.WithStatus(http.StatusCreated),
       velsu.WithSummary("Create an item"),
       velsu.WithTags("items"),
       velsu.WithMCPTool("create_item", "Validate and create an item"),
   )
   ```
3. **Single Source of Truth:** Go request/response structs and `validate` tags drive:
   - Registration-time type & tag compatibility checking (`validate.CompileType`)
   - Runtime validation (recursive structs/pointers/slices/maps, exact `int64`/`uint64` bounds, RFC 9457 `422`)
   - OpenAPI `3.1.0` JSON Schema generation (`GET /openapi.json` & toggleable offline `GET /docs`)
   - MCP tool JSON Schema (`$defs`) and direct handler execution (zero loopback overhead)
4. **Defense in Depth & Explicit Lifecycles:**
   - **Route Freezing:** `Router.Freeze()` acquires `r.mu.Lock()` before setting the frozen flag on `ServeHTTP`, `App.Serve`, first `/openapi.json` build, and first `/mcp` request so REST, OpenAPI, and MCP metadata can never drift.
   - **Unified Policy Enforcement:** Transport-independent `Authorizer` policies run identically for REST and MCP; `WithMCPTool` on a non-root group with opaque raw HTTP middleware panics loudly, and root middleware requires either an `Authorizer` or explicit `WithAllowPublicMCP()`.
   - **MCP Transport Boundary:** Origin allowlist validation (`403`), optional `Authenticator` (`401`), `ToolAuthorizer`, and `Observer` (`*telemetry.Collector`), strict single-message full-body parsing, conflicting version rejection (`-32602`), non-object `inputSchema` wrapping (`{"value": ...}`), exact raw JSON-RPC ID preservation, and trusted `CancelScope`-only cancellation with duplicate active ID rejection (`-32600`), bounded TTL (`4096`/`10m`), and generation-checked cleanup.
   - **Observability Safety:** Shared `middleware.WithRouteScope` preserves canonical route templates across `r.WithContext` clones and fires optional `RouteMatchHook`; panic-order-independent finalization (including `http.ErrAbortHandler`); bounded MCP tool outcome metrics separate from HTTP `2xx`.
   - **Safe Responses & Timeouts:** Marshal-before-header HTTP `500` RFC 9457 fallback, bounded request bodies, production server timeouts with explicit `WithWriteTimeout(0)` override and automatic SSE write-deadline clearing, and HTTP 1xx informational header passthrough.
5. **Modular Integration Boundary:** Heavy drivers (`pgx/v5`, `modernc.org/sqlite`, future Valkey/S3/OTel/auth-crypto) always live in separate Go modules under `integrations/` so downstream apps pay only for what they import and core stays strictly zero-dependency.
