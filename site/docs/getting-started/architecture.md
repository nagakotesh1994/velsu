---
id: architecture
title: Architecture
---

Velsu is designed as a **standalone, reusable Go module** with a strict boundary between the zero-dependency core and external integrations.

## High-Level Diagram

```mermaid
flowchart TD
    Client["HTTP / Browser / AI Agent"] --> RootMW["Root Middleware (RequestID, Telemetry, Logger, Recover, CORS)"]
    RootMW --> Freeze{"Frozen net/http.ServeMux"}
    Freeze --> REST["Typed REST Routes (HandleTyped)"]
    Freeze --> OpenAPI["GET /openapi.json & /docs"]
    Freeze --> MCP["POST /mcp (Origin + Auth + JSON-RPC 2.0)"]
    Freeze --> SSE["SSE Streams (NewSSE / StreamSSE)"]
    REST --> Auth["Unified Authorizer"]
    MCP --> Auth
    Auth --> Validate["Recursive Validator (CompileType + Validate)"]
    Validate --> Handler["Your Business Logic"]
    Handler --> Resp["Buffered JSON / RFC 9457 Problem Details"]
```

## Repository Layout

```text
velsu/
├── go.mod                    # github.com/nagakotesh1994/velsu (0 external deps)
├── velsu.go                  # Root API (New, App, Handle, Run, Serve, options)
├── cmd/velsu/                # Standalone CLI (make:migration, version, help)
├── pkg/
│   ├── router/               # ServeMux wrapper, groups, Authorizer, Freeze, HandleTyped
│   ├── middleware/           # Chain, RequestID, Logger, Recover, CORS
│   ├── response/             # Buffered JSON, RFC 9457 Problem Details, SSE
│   ├── validate/             # Recursive validator, exact int bounds, CompileType
│   ├── openapi/              # OpenAPI 3.1 generator, JSON Schema ($defs), /docs
│   ├── mcp/                  # Dual-version MCP (2025-03-26 + 2026-07-28)
│   ├── telemetry/            # Atomic HTTP metrics, Prometheus handler, Hook
│   └── migrate/              # SQL/Go migrations (postgres, sqlite, mysql) & RunCLI
├── integrations/             # Separate Go modules (external deps kept out of core)
│   ├── mcpsdk/               # Official modelcontextprotocol/go-sdk v1.9.1 tests
│   └── migrate-tests/        # Real modernc.org/sqlite + optional pgx/v5 tests
├── examples/
│   ├── basic/                # REST + validation + OpenAPI 3.1 + MCP + SSE demo
│   └── migrations/           # embed.FS + migrate.RunCLI wiring example
├── site/                     # This Docusaurus documentation site
└── docs/                     # Markdown architecture, migration, and roadmap docs
```

## Key Architectural Invariants

1. **Zero-dependency core:** Never add third-party packages to root `go.mod`. Drivers and SDKs live in separate modules under `integrations/*/go.mod`.
2. **Standalone framework:** Business logic, domain databases, frontend apps, and Dockerfiles belong in **your application repository**, which imports `github.com/nagakotesh1994/velsu`.
3. **Deterministic route freezing:** `Router.ServeHTTP`, `App.Serve`, first `/openapi.json` build, and first `/mcp` request call `Freeze()`, preventing REST, OpenAPI, and MCP metadata from drifting apart.
4. **Unified authorization:** Transport-independent `Authorizer` functions run identically before both REST and MCP typed handlers.
5. **No silent errors:** Unexpected internal errors are logged via `log/slog` and sanitized to HTTP `500 INTERNAL_ERROR` before reaching clients.
