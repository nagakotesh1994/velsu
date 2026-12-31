---
id: mcp-tools
title: "04. Exposing Typed Routes as MCP Tools"
---

## What You'll Build

A hardened dual-version MCP endpoint (`POST /mcp`) exposing an opted-in typed route with `Origin` validation, unified REST + MCP `Authorizer` policy, `2025-03-26` batch support, and stateless `2026-07-28` discovery.

## Prerequisites

- Completed [Tutorial 02](/docs/tutorials/routing-middleware-errors) and [Tutorial 03](/docs/tutorials/validation-and-openapi).

## Complete Working Code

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
	"github.com/nagakotesh1994/velsu/pkg/response"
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
	app := velsu.New(velsu.WithLogger(logger))

	mcp.Register(app, mcp.Config{
		Name:           "velsu-items-mcp",
		Version:        "0.2.0",
		AllowedOrigins: []string{"https://app.example.com"},
		ToolAuthorizer: func(ctx context.Context, toolName string) error {
			return nil
		},
	})

	api := app.Group("/api/v1")
	api.Authorize(func(ctx context.Context) error {
		// Replace with real auth principal check in production.
		return nil
	})

	velsu.Handle(api, "POST /items", func(ctx context.Context, req CreateItemReq) (ItemRes, error) {
		if req.Name == "forbidden" {
			return ItemRes{}, response.NewProblemError(http.StatusForbidden, "FORBIDDEN", "reserved name")
		}
		return ItemRes{ID: "item-1", Name: req.Name}, nil
	},
		velsu.WithStatus(http.StatusCreated),
		velsu.WithSummary("Create an item"),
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

## Run & Test Commands

```bash
go run .
```

```bash
# 1. MCP 2025-03-26 initialize
curl -s -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":9007199254740993,"method":"initialize","params":{}}'

# 2. List tools (returns create_item with JSON Schema)
curl -s -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'

# 3. Call tool (valid)
curl -s -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_item","arguments":{"name":"Shakti Vel","category":"relic"}}}'

# 4. Stateless 2026-07-28 server/discover
curl -s -X POST http://localhost:8080/mcp \
  -H "Content-Type: application/json" \
  -H "Mcp-Method: server/discover" \
  -d '{"jsonrpc":"2.0","id":4,"method":"server/discover"}'

# 5. Untrusted Origin rejected with HTTP 403
curl -i -X POST http://localhost:8080/mcp \
  -H "Origin: https://evil.example.com" \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":5,"method":"ping"}'
```

## Expected Output

- Step 1 preserves exact large integer ID `9007199254740993`.
- Step 3 returns `isError: false` with `{"id":"item-1","name":"Shakti Vel"}`.
- Step 4 returns `protocolVersion: "2026-07-28"`, `supportedProtocolVersions`, and `_meta` with no `Mcp-Session-Id`.
- Step 5 returns HTTP `403 ORIGIN_FORBIDDEN`.

## Common Mistakes / Troubleshooting

- **Registering two MCP routes with the same tool name:** Fails loudly with a panic at registration (or via `mcp.ValidateTools(app)`).
- **Putting raw HTTP middleware on a group with `WithMCPTool`:** Panics at registration—move policy logic into `group.Authorize(...)` or `velsu.WithAuthorizer(...)`.
- **Adding root HTTP middleware with `WithMCPTool`:** Also panics unless the route declares an `Authorizer` or explicit `velsu.WithAllowPublicMCP()`.
- **Conflicting protocol versions:** Sending different values in `MCP-Protocol-Version` header and `_meta.protocolVersion` returns `-32602`.
- **Browser calls blocked with 403:** Add the exact frontend origin (scheme + host + port, no trailing slash or path) to `AllowedOrigins`.
