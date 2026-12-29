# ARCHITECTURE.md — Velsu System Design

## 1. Repository Layout
```text
velsu/
├── AGENT.md                  # AI agent instructions & constraints
├── go.mod                    # github.com/nagakotesh1994/velsu (Go 1.24+, zero deps)
├── velsu.go                  # Root ergonomic API (New, App, Handle, Run, Serve)
├── velsu_test.go             # End-to-end & graceful shutdown tests
├── docs/
│   ├── ARCHITECTURE.md       # This document
│   └── ALL_PHASES_ROADMAP.md # Phased framework roadmap
├── pkg/
│   ├── router/               # net/http.ServeMux wrapper, groups, metadata, HandleTyped[Req, Res]
│   ├── middleware/           # Chain, RequestID, Logger (slog), Recover, CORS
│   ├── response/             # Buffered JSON helpers & RFC 9457 Problem Details errors
│   ├── validate/             # Zero-dep struct-tag validator (422 Problem Details)
│   ├── openapi/              # OpenAPI 3.1 generator + /openapi.json & /docs + standalone schema builder
│   ├── mcp/                  # Model Context Protocol (JSON-RPC 2.0) tool adapter
│   ├── telemetry/            # Zero-dep HTTP metrics, Prometheus handler, & tracing/metrics hooks
│   └── auth/                 # Optional: minimal auth interfaces & RBAC middleware (planned)
└── examples/
    └── basic/
        └── main.go           # Minimal runnable server demonstrating framework usage
```

## 2. Core Design Principles
1. **Standard Library First:** `velsu.New()` builds directly on Go's `net/http.ServeMux` (Go 1.22+ method + path patterns) for longevity, minimal overhead, and zero dependency risk.
2. **Typed Handler Ergonomics:**
   ```go
   app := velsu.New()
   api := app.Group("/api/v1")

   velsu.Handle(api, "POST /items", func(ctx context.Context, req CreateItemReq) (CreateItemRes, error) {
       return CreateItemRes{ID: "123", Name: req.Name}, nil
   }, velsu.WithStatus(http.StatusCreated), velsu.WithSummary("Create an item"), velsu.WithTags("items"))
   ```
3. **Single Source of Truth:** Go request/response structs and `validate` tags drive:
   - Runtime request validation (RFC 9457 `422 Unprocessable Entity` with field errors)
   - OpenAPI 3.1 JSON Schema generation (`GET /openapi.json` & toggleable `GET /docs`)
   - Future MCP tool schemas (`pkg/mcp`) so AI agents stay in sync with HTTP APIs
4. **Safe Defaults & Explicit Opt-Ins:**
   - Root middleware runs through a lock-free compiled handler covering 404/405 responses too.
   - `HandleTyped` enforces configurable max request body size, validates single JSON values, permits unknown fields by default (opt-in `WithDisallowUnknownFields()`), and sanitizes unexpected errors to `500 INTERNAL_ERROR`.
   - `CORS` never emits `Access-Control-Allow-Origin: *` alongside `Access-Control-Allow-Credentials: true`.
   - Graceful shutdown with production timeouts (`ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`, `ShutdownTimeout`).
5. **Open-Source Ready:** Strictly decoupled from any consuming application so downstream services import `github.com/nagakotesh1994/velsu` cleanly as a Go module.
