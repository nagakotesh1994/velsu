---
id: sse-and-shutdown
title: SSE Streaming & Graceful Shutdown
---

## Server-Sent Events (`pkg/response`)

Use `response.StreamSSE` or `response.NewSSE(w)` to stream real-time events over HTTP:

```go
api.Get("/events", func(w http.ResponseWriter, r *http.Request) {
	err := response.StreamSSE(r, w, func(ctx context.Context, sse *response.SSEWriter) error {
		for i := 1; i <= 3; i++ {
			select {
			case <-ctx.Done():
				return ctx.Err()
			default:
			}
			if err := sse.SendJSON("tick", map[string]any{"seq": i}); err != nil {
				return err
			}
		}
		return sse.Send(response.SSEEvent{Event: "done", Data: "stream complete"})
	})
	if err != nil && r.Context().Err() == nil {
		logger.ErrorContext(r.Context(), "SSE stream error", slog.Any("error", err))
	}
})
```

Built-in protections:
- Sets `Content-Type: text/event-stream; charset=utf-8`, `Cache-Control: no-cache`, `Connection: keep-alive`, and `X-Accel-Buffering: no`.
- Calls `http.ResponseController.SetWriteDeadline(time.Time{})` in `NewSSE` (ignoring `http.ErrNotSupported` on test recorders) so server-wide `WriteTimeout` does not kill long-lived streams. Use `sse.SetWriteDeadline(deadline)` for custom per-stream deadlines.
- Strips `\r`/`\n` from `ID`, `Event`, and `Comment` fields to prevent frame injection, and splits multi-line `Data` properly.
- Returns an explicit error wrapping `http.ErrNotSupported` if flushing is unsupported.

## Timeouts & Graceful Shutdown (`velsu.App`)

Default server timeouts on `velsu.New()`:
- `ReadHeaderTimeout`: `5s`
- `ReadTimeout`: `15s`
- `WriteTimeout`: `30s` (override or disable with `velsu.WithWriteTimeout(0)`)
- `IdleTimeout`: `60s`
- `ShutdownTimeout`: `10s`

Use `signal.NotifyContext` with `app.Run(ctx, ":8080")` (or `app.Serve(ctx, listener)` in tests) to freeze the router before accepting traffic and drain in-flight requests cleanly on `SIGINT`/`SIGTERM`.
