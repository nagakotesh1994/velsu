# Velsu

A lightweight, reusable, zero-dependency Go web framework built directly on the standard `net/http` library.

Named after Lord Kartikeya's *Shakti Vel* spear—focused, fast, and minimal.

## Features

- **Zero third-party dependencies** — pure Go `1.24+` standard library (`net/http`, `log/slog`, `encoding/json`, `reflect`, `crypto/rand`).
- **Ergonomic routing on `http.ServeMux`** — nested isolated route groups, Go 1.22+ method + path patterns, lock-free root middleware dispatch (covers `404`/`405` responses too).
- **Generic typed handlers (`velsu.Handle[Req, Res]`)** — JSON decoding with body-size limits, single-value validation, optional strict unknown-field rejection (`WithDisallowUnknownFields`), and automatic struct-tag validation.
- **RFC 9457 Problem Details (`pkg/response`)** — `application/problem+json` error responses with structured `errors[]` for `422 Unprocessable Entity` validation failures, plus safe error sanitization for unexpected errors.
- **Auto OpenAPI 3.1 (`pkg/openapi`)** — reflects over registered routes and Go structs (nested/embedded structs, slices, maps, pointers, `validate` tags, cycle guards) to serve `GET /openapi.json` and a toggleable offline-friendly `GET /docs`.
- **AI-Native MCP adapter (`pkg/mcp`)** — opt routes in with `velsu.WithMCPTool(...)` to expose them over JSON-RPC 2.0 `POST /mcp`, reusing the exact same Go structs, JSON Schema (`$defs`), validation, and handler closure.
- **Server-Sent Events (`pkg/response`)** — `SSEWriter` / `StreamSSE` built on `http.ResponseController` with header-injection sanitization and multi-line framing.
- **Lightweight observability (`pkg/telemetry`)** — atomic HTTP metrics, Prometheus text exposition (`MetricsHandler`), `r.Pattern`-based cardinality protection, and optional `Hook` interface for tracing/metrics backends.
- **Production server defaults** — graceful shutdown via `context.Context` with `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`, and `ShutdownTimeout`.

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
	mcp.Register(app, mcp.Config{Name: "my-api", Version: "1.0.0"})

	app.Get("/metrics", metrics.MetricsHandler())

	api := app.Group("/api/v1")
	velsu.Handle(api, "POST /items", func(ctx context.Context, req CreateItemReq) (ItemRes, error) {
		return ItemRes{ID: "item-1", Name: req.Name}, nil
	},
		velsu.WithStatus(http.StatusCreated),
		velsu.WithSummary("Create an item"),
		velsu.WithTags("items"),
		velsu.WithMCPTool("create_item", "Validate and create a new item"),
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx, ":8080"); err != nil {
		logger.Error("server failed", slog.Any("error", err))
		os.Exit(1)
	}
}
```

Run the bundled example:

```bash
go run ./examples/basic
```

## Packages

| Package | Purpose |
| --- | --- |
| `velsu` | Root API: `New`, `App`, `Handle[Req, Res]`, `Run`/`Serve`, re-exported options |
| `pkg/router` | `Router` wrapping `*http.ServeMux`, nested `Group`s, metadata, `HandleTyped` |
| `pkg/middleware` | `Chain`, `RequestID`, `Logger` (`slog`), `Recover`, spec-safe `CORS` |
| `pkg/response` | Buffered `JSON`, RFC 9457 Problem Details errors, and SSE streaming helpers |
| `pkg/validate` | Zero-dependency struct-tag validator (`required`, `omitempty`, `min`, `max`, `oneof`, `email`, `url`) |
| `pkg/openapi` | OpenAPI `3.1.0` spec builder, standalone JSON Schema (`$defs`), `/openapi.json`, toggleable `/docs` |
| `pkg/mcp` | JSON-RPC `2.0` MCP server endpoint reusing typed route schemas and handlers |
| `pkg/telemetry` | Atomic HTTP metrics, Prometheus exposition handler, and tracing/metrics `Hook` interface |

## Benchmarks vs. Standard `net/http`

Measured on Windows/amd64, Go 1.27.1, AMD Ryzen 5 5600H (`go test -bench=. -benchmem -benchtime=250ms -run=^$ ./pkg/router`):

| Benchmark | ns/op | B/op | allocs/op |
| --- | ---: | ---: | ---: |
| `BenchmarkStdMuxStatic` | 679.0 | 1024 | 10 |
| `BenchmarkVelsuStatic` | 712.2 | 1024 | 10 |
| `BenchmarkStdMuxPathParam` | 1510 | 1200 | 14 |
| `BenchmarkVelsuPathParam` | 1526 | 1200 | 14 |
| `BenchmarkStdMuxJSONPost` (decode only) | 4545 | 6862 | 29 |
| `BenchmarkVelsuTypedJSONPost` (decode + body cap + single-value check + validate) | 8778 | 7287 | 37 |
| `BenchmarkVelsuWithMiddlewareStack` (`RequestID` + `Recover` + `CORS`) | 1473 | 1512 | 17 |

Static and path-parameter routing add **0 extra allocations** over raw `net/http.ServeMux`.

## Verification

```bash
go vet ./...
go test -cover ./...
go build ./...
```

On platforms with CGO enabled (including GitHub Actions CI), run with the race detector:

```bash
go test -race -cover ./...
```

## Documentation

- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- [docs/ALL_PHASES_ROADMAP.md](docs/ALL_PHASES_ROADMAP.md)
- [AGENT.md](AGENT.md)

## License

Licensed under the [Apache License 2.0](LICENSE).
