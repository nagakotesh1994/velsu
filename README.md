# Velsu

A lightweight, reusable, zero-dependency, AI-native Go API framework built directly on the standard `net/http` library.

Named after Lord Kartikeya's *Shakti Vel* spear—focused, fast, and minimal.

## Features

- **Zero third-party dependencies** — core `go.mod` uses only the Go standard library (`net/http`, `database/sql`, `io/fs`, `embed`, `log/slog`, `encoding/json`, `reflect`, `crypto/rand`, `crypto/sha256`, `flag`). External drivers and SDK tests live in separate modules under `integrations/`.
- **Hardened routing on `http.ServeMux` (`pkg/router`)** — isolated nested groups, lock-free root middleware dispatch (covers `404`/`405`), `defer`-protected registration mutex, and deterministic `Freeze()` lifecycle preventing REST/OpenAPI/MCP drift.
- **Unified REST & MCP Authorization (`Authorizer`)** — attach transport-independent policies via `r.Authorize(...)` or `velsu.WithAuthorizer(...)` so REST and MCP enforce identical access control. Exposing `WithMCPTool` on a group with opaque raw HTTP middleware fails loudly at registration.
- **Generic typed handlers (`velsu.Handle[Req, Res]`)** — JSON decoding with body-size caps, single-value enforcement, `null`/nil rejection, opt-in `WithDisallowUnknownFields`, registration-time `CompileType` tag checks, and encode-before-header HTTP `500` RFC 9457 fallbacks.
- **Recursive Validation (`pkg/validate`)** — zero-dep validator supporting structs, pointers, slices, arrays, and maps (sorted keys), exact `int64`/`uint64` bounds (`min`/`max`), `required`, `omitempty`, `oneof`, `email`, and `url`.
- **RFC 9457 Problem Details & SSE (`pkg/response`)** — `application/problem+json` error responses (`422` structured `errors[]`), sanitized `500` responses, and `SSEWriter`/`StreamSSE` with header-injection sanitization and automatic write-deadline clearing via `http.ResponseController`.
- **Auto OpenAPI 3.1 (`pkg/openapi`)** — reflects over registered routes and Go structs (nested/embedded structs, slices, maps, pointers, `validate` tags, cycle guards) to serve `GET /openapi.json` and a toggleable offline-friendly `GET /docs`.
- **Dual-Version MCP Engine (`pkg/mcp`)** — opt routes in with `velsu.WithMCPTool(...)` over JSON-RPC 2.0 `POST /mcp` supporting:
  - **`2025-03-26` (Streamable HTTP):** incoming batch arrays, `initialize`, `ping`, caller-scoped `notifications/cancelled`.
  - **`2026-07-28` (stateless):** `server/discover`, `_meta` negotiation, `Mcp-Method`/`Mcp-Name` verification, `resultType`, disconnect = cancel, no `Mcp-Session-Id`.
  - Enforced `Origin` allowlist (`403`), optional `Authenticator` (`401`) & `ToolAuthorizer`, strict single-message EOF parsing, exact raw JSON-RPC ID preservation (`9007199254740993`), and unique tool-name enforcement.
  - Verified against the official `github.com/modelcontextprotocol/go-sdk v1.9.1` inside `integrations/mcpsdk/`.
- **Laravel-Inspired Database Migrations (`pkg/migrate`, `cmd/velsu`)** — SQL/Go migrations for PostgreSQL, SQLite, and MySQL with single-`*sql.Conn` advisory locks, LF-normalized SHA-256 checksums, drift detection, batch/`--step` rollback, production guards (`--force`, `--allow-destructive`), `RedactDSN`, and reusable `RunCLI`.
- **Lightweight Observability (`pkg/telemetry`)** — atomic HTTP metrics, bounded method cardinality (unknown methods → `OTHER`), `r.Pattern` route bucketing, Prometheus text exposition, 1xx-safe `statusWriter`, and optional `Hook` interface.

## Install

```bash
go get github.com/nagakotesh1994/velsu
```

## Quickstart

```go
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/nagakotesh1994/velsu"
	"github.com/nagakotesh1994/velsu/pkg/mcp"
	"github.com/nagakotesh1994/velsu/pkg/middleware"
	"github.com/nagakotesh1994/velsu/pkg/openapi"
	"github.com/nagakotesh1994/velsu/pkg/telemetry"
)

type CreateItemReq struct {
	Name     string `json:"name" validate:"required,min=2,max=50"`
	Category string `json:"category,omitempty" validate:"omitempty,oneof=tool weapon relic"`
}

type ItemRes struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	metrics := telemetry.New()

	app := velsu.New(velsu.WithLogger(logger))
	app.Use(
		middleware.RequestID(),
		metrics.Middleware(),
		middleware.Logger(logger),
		middleware.Recover(logger),
		middleware.CORS(middleware.CORSConfig{AllowedOrigins: []string{"*"}}),
	)

	openapi.Register(app, openapi.Config{
		Title:       "My API",
		Version:     "1.0.0",
		DisableDocs: os.Getenv("DISABLE_DOCS") == "true",
	})
	mcp.Register(app, mcp.Config{
		Name:           "my-api",
		Version:        "1.0.0",
		AllowedOrigins: []string{"https://app.example.com"},
	})

	// Serve /metrics on a private admin listener or protected route in production.
	app.Get("/metrics", metrics.MetricsHandler())

	api := app.Group("/api/v1")
	velsu.Handle(api, "POST /items", func(ctx context.Context, req CreateItemReq) (ItemRes, error) {
		return ItemRes{ID: "item-1", Name: req.Name}, nil
	},
		velsu.WithStatus(http.StatusCreated),
		velsu.WithSummary("Create an item"),
		velsu.WithTags("items"),
		velsu.WithMCPTool("create_item", "Validate and create a new item"),
		// Required when root HTTP middleware is registered: use Authorize / WithAuthorizer
		// for protected routes, or WithAllowPublicMCP() explicitly for public tools.
		velsu.WithAllowPublicMCP(),
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx, ":8080"); err != nil {
		logger.Error("server failed", slog.Any("error", err))
		os.Exit(1)
	}
}
```

Run the bundled examples:

```bash
go run ./examples/basic
go run ./examples/migrations
```

## Packages

| Package | Purpose |
| --- | --- |
| `velsu` | Root API: `New`, `App`, `Handle[Req, Res]`, `Authorizer`, `WithWriteTimeout`, `Run`/`Serve` |
| `pkg/router` | `Router` wrapping `*http.ServeMux`, nested `Group`s, `Freeze()`, unified `Authorizer`, `HandleTyped` |
| `pkg/middleware` | `Chain`, `RequestID`, `Logger` (`slog`), `Recover`, spec-safe `CORS`, 1xx-safe `statusWriter` |
| `pkg/response` | Buffered `JSON`, RFC 9457 Problem Details errors, and deadline-safe SSE streaming helpers |
| `pkg/validate` | Recursive struct/slice/map validator, exact `int64`/`uint64` bounds, registration-time `CompileType` |
| `pkg/openapi` | OpenAPI `3.1.0` spec builder, standalone JSON Schema (`$defs`), `/openapi.json`, toggleable `/docs` |
| `pkg/mcp` | Dual-version JSON-RPC `2.0` MCP engine (`2025-03-26` + stateless `2026-07-28`), Origin/auth, cancellation |
| `pkg/telemetry` | Atomic HTTP metrics, bounded method labels (`OTHER`), Prometheus exposition, `Hook` interface |
| `pkg/migrate` | Zero-dep SQL/Go migrations (`postgres`, `sqlite`, `mysql`), advisory locks, checksums, `RunCLI` |
| `cmd/velsu` | Standalone zero-dep CLI (`make:migration`, `version`, `help`) |

### Isolated Integration Test Modules

| Module | Purpose |
| --- | --- |
| `integrations/mcpsdk` | Official `github.com/modelcontextprotocol/go-sdk v1.9.1` interoperability tests |
| `integrations/migrate-tests` | Real `modernc.org/sqlite v1.64.0` + CLI tests and optional `pgx/v5 v5.14.1` PostgreSQL tests |

## Benchmarks vs. Standard `net/http`

Measured on Windows/amd64, Go `1.27.1`, AMD Ryzen 5 5600H (initial core baseline prior to Phase 1 hardening; run `go test -bench=. -benchmem -benchtime=250ms -run=^$ ./pkg/router` to measure locally):

| Benchmark | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| `BenchmarkStdMuxStatic` | 679.0 | 1024 | 10 |
| `BenchmarkVelsuStatic` | 712.2 | 1024 | 10 |
| `BenchmarkStdMuxPathParam` | 1510 | 1200 | 14 |
| `BenchmarkVelsuPathParam` | 1526 | 1200 | 14 |
| `BenchmarkStdMuxJSONPost` (decode only) | 4545 | 6862 | 29 |
| `BenchmarkVelsuTypedJSONPost` (decode + body cap + single-value check + validate) | 8778 | 7287 | 37 |
| `BenchmarkVelsuWithMiddlewareStack` (`RequestID` + `Recover` + `CORS`) | 1473 | 1512 | 17 |

Static and path-parameter routing added **0 extra allocations** over raw `net/http.ServeMux`.

## Verification

```bash
# Core module (0 external dependencies)
go vet ./...
go test -race -cover ./...   # or `go test -cover ./...` on Windows without GCC
go build ./...

# Isolated integration test modules
(cd integrations/mcpsdk && go test -v ./...)
(cd integrations/migrate-tests && go vet ./... && go test -v -cover ./...)
```

## Documentation

- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- [docs/MIGRATIONS.md](docs/MIGRATIONS.md)
- [docs/ALL_PHASES_ROADMAP.md](docs/ALL_PHASES_ROADMAP.md)
- [integrations/migrate-tests/README.md](integrations/migrate-tests/README.md)
- [AGENT.md](AGENT.md)

## License

Licensed under the [Apache License 2.0](LICENSE).
