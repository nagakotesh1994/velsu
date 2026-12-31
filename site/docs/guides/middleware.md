---
id: middleware
title: Middleware
---

Middleware lets you run code before or after a request reaches a route. For example, you can give every request an ID so a developer can find the matching log entry when a user reports a problem.

## Adding a request ID

Start with the [routing example](/docs/guides/routing-and-groups). Add the middleware package to the import block.

```go
"github.com/nagakotesh1994/velsu/pkg/middleware"
```

Place the following line immediately after `app := velsu.New()`.

```go
app.Use(middleware.RequestID())
```

Restart your server. Send a request with a known ID and inspect the response headers.

```bash
curl -i -H "X-Request-ID: demo-42" http://127.0.0.1:8080/hello
```

The response includes `X-Request-ID: demo-42`. Omit the header and Velsu generates an ID for you. On Windows PowerShell, use `curl.exe` for this command.

### Reading the ID inside a handler

You can also retrieve the ID from the request context. Add this route before starting the server.

```go
app.Get("/trace", func(w http.ResponseWriter, r *http.Request) {
    id := middleware.RequestIDFromContext(r.Context())
    w.Header().Set("Content-Type", "text/plain; charset=utf-8")
    fmt.Fprintf(w, "Request ID: %s", id)
})
```

Try the same command with `/trace` instead of `/hello`. The response body now reads `Request ID: demo-42`.

## Middleware order

The first middleware you register runs first on the way in and last on the way out. To log a request and catch handler panics, replace the single `app.Use` call above with the following block. Import `log/slog` for the logger.

```go
logger := slog.Default()
app.Use(
    middleware.RequestID(),
    middleware.Logger(logger),
    middleware.Recover(logger),
)
```

The logger sees the ID because `RequestID` runs first. Recovery runs inside the logger, so the logger can record the HTTP 500 response if a handler panics before writing headers.

## Built-In Middleware

| Middleware | Purpose |
| --- | --- |
| `middleware.Chain(h, mws...)` | Applies middleware in registration order (first runs outermost) |
| `middleware.RequestID()` | Reuses valid incoming `X-Request-ID` (printable ASCII, ≤128 bytes) or generates a 128-bit `crypto/rand` hex ID; stores in context (`RequestIDFromContext(ctx)`) |
| `middleware.Logger(logger)` | Logs `method`, `path`, `status`, `bytes`, `duration`, and `request_id` via `log/slog` (`INFO` for `<400`, `WARN` for `4xx`, `ERROR` for `5xx`) |
| `middleware.Recover(logger)` | Catches panics, logs stack trace via `slog`, writes RFC 9457 `500 INTERNAL_ERROR` if headers aren't sent, and re-panics `http.ErrAbortHandler` |
| `middleware.CORS(cfg)` | Spec-safe CORS handling; never emits `Access-Control-Allow-Origin: *` alongside `Access-Control-Allow-Credentials: true`; returns `403` on disallowed preflight `OPTIONS` |

## Allowing browser requests

If your frontend runs at `https://app.example.com`, add CORS to the same stack. Replace the example origin with the exact origin of your frontend.

```go
app.Use(
	middleware.RequestID(),
	middleware.Logger(logger),
	middleware.Recover(logger),
	middleware.CORS(middleware.CORSConfig{
		AllowedOrigins:   []string{"https://app.example.com"},
		AllowCredentials: true,
		ExposedHeaders:   []string{middleware.HeaderRequestID},
		MaxAge:           600,
	}),
)
```

## HTTP 1xx & `http.ResponseController` Safety

`middleware`'s internal `statusWriter` implements `Unwrap() http.ResponseWriter` so `http.ResponseController` continues to support `Flush`, `Hijack`, and deadlines. Interim HTTP `1xx` statuses (such as `100 Continue` and `103 Early Hints`, excluding `101 Switching Protocols`) pass through without latching the final status code or `wroteHeader`.
