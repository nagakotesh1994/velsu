---
id: sse-streaming
title: "05. Real-Time SSE Streaming"
---

## What You'll Build

A Server-Sent Events endpoint (`GET /api/v1/events`) that clears the server-wide write deadline, streams JSON events, handles client disconnects cleanly via `ctx.Done()`, and prevents SSE frame injection.

## Prerequisites

- Completed [Tutorial 01](/docs/tutorials/first-json-api).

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
	"time"

	"github.com/nagakotesh1994/velsu"
	"github.com/nagakotesh1994/velsu/pkg/response"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	app := velsu.New(velsu.WithLogger(logger))

	api := app.Group("/api/v1")
	api.Get("/events", func(w http.ResponseWriter, r *http.Request) {
		err := response.StreamSSE(r, w, func(ctx context.Context, sse *response.SSEWriter) error {
			for i := 1; i <= 3; i++ {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
				}
				if err := sse.SendJSON("tick", map[string]any{
					"seq":  i,
					"time": time.Now().UTC().Format(time.RFC3339),
				}); err != nil {
					return err
				}
				if i < 3 {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(300 * time.Millisecond):
					}
				}
			}
			return sse.Send(response.SSEEvent{Event: "done", Data: "stream complete"})
		})
		if err != nil && r.Context().Err() == nil {
			logger.ErrorContext(r.Context(), "SSE stream error", slog.Any("error", err))
		}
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
curl -N http://localhost:8080/api/v1/events
```

## Expected Output

```text
event: tick
data: {"seq":1,"time":"2026-12-31T08:00:00Z"}

event: tick
data: {"seq":2,"time":"2026-12-31T08:00:00Z"}

event: tick
data: {"seq":3,"time":"2026-12-31T08:00:00Z"}

event: done
data: stream complete
```

## Common Mistakes / Troubleshooting

- **Wrapping `ResponseWriter` without `Unwrap()`:** Breaks `http.ResponseController` flushing and write-deadline clearing. Always implement `Unwrap() http.ResponseWriter` on custom wrappers.
- **Disabling `WriteTimeout` globally:** Prefer letting `NewSSE` clear only the SSE connection's deadline; pass `velsu.WithWriteTimeout(0)` only if you want no server-wide write timeout at all.
