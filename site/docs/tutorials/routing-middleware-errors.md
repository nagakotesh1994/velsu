---
id: routing-middleware-errors
title: "02. Route Groups, Middleware & Errors"
---

## What You'll Build

An API with composable root middleware (`RequestID`, `Logger`, `Recover`, `CORS`), isolated route groups, unified `Authorizer` policy enforcement, and sanitized RFC 9457 Problem Details error responses.

## Prerequisites

- Completed [Tutorial 01](/docs/tutorials/first-json-api).

## Complete Working Code

```go
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/nagakotesh1994/velsu"
	"github.com/nagakotesh1994/velsu/pkg/middleware"
	"github.com/nagakotesh1994/velsu/pkg/response"
)

func requireAdminHeader(ctx context.Context) error {
	if role, _ := ctx.Value(roleKey{}).(string); role != "admin" {
		return response.NewProblemError(http.StatusForbidden, "FORBIDDEN", "admin role required")
	}
	return nil
}

type roleKey struct{}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	app := velsu.New(velsu.WithLogger(logger))

	app.Use(
		middleware.RequestID(),
		middleware.Logger(logger),
		middleware.Recover(logger),
		middleware.CORS(middleware.CORSConfig{
			AllowedOrigins:   []string{"https://app.example.com"},
			AllowCredentials: true,
		}),
		func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ctx := context.WithValue(r.Context(), roleKey{}, r.Header.Get("X-Demo-Role"))
				next.ServeHTTP(w, r.WithContext(ctx))
			})
		},
	)

	admin := app.Group("/api/v1/admin")
	admin.Authorize(requireAdminHeader)

	velsu.Handle(admin, "GET /status", func(ctx context.Context, _ velsu.Empty) (map[string]string, error) {
		return map[string]string{"request_id": middleware.RequestIDFromContext(ctx)}, nil
	})

	velsu.Handle(app, "GET /boom", func(ctx context.Context, _ velsu.Empty) (velsu.Empty, error) {
		return velsu.Empty{}, errors.New("secret internal db password")
	})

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
# Denied (403 Problem Details)
curl -i http://localhost:8080/api/v1/admin/status

# Allowed (200 OK with X-Request-ID)
curl -i -H "X-Demo-Role: admin" http://localhost:8080/api/v1/admin/status

# Sanitized unexpected error (500 without leaking secret string)
curl -i http://localhost:8080/boom
```

## Expected Output

- `/api/v1/admin/status` without header → HTTP `403`, `code: "FORBIDDEN"`.
- `/api/v1/admin/status` with `X-Demo-Role: admin` → HTTP `200` with `{"request_id":"..."}` and `X-Request-ID` header.
- `/boom` → HTTP `500` with `detail: "an internal error occurred"` (internal error logged only via `slog`).

## Common Mistakes / Troubleshooting

- **Using `AllowedOrigins: []string{"*"}` with `AllowCredentials: true`:** Per the Fetch specification, Velsu refuses to echo `*` with credentials—specify exact origins.
- **Putting auth only in raw group HTTP middleware on MCP-enabled groups:** Use `admin.Authorize(...)` so both REST and MCP enforce the same policy.
