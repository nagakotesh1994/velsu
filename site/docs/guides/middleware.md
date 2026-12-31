---
id: middleware
title: Middleware Pipeline
---

`pkg/middleware` provides composable `func(http.Handler) http.Handler` middleware using only the Go standard library.

## Built-In Middleware

| Middleware | Purpose |
| --- | --- |
| `middleware.Chain(h, mws...)` | Applies middleware in registration order (first runs outermost) |
| `middleware.RequestID()` | Reuses valid incoming `X-Request-ID` (printable ASCII, ≤128 bytes) or generates a 128-bit `crypto/rand` hex ID; stores in context (`RequestIDFromContext(ctx)`) |
| `middleware.Logger(logger)` | Logs `method`, `path`, `status`, `bytes`, `duration`, and `request_id` via `log/slog` (`INFO` for `<400`, `WARN` for `4xx`, `ERROR` for `5xx`) |
| `middleware.Recover(logger)` | Catches panics, logs stack trace via `slog`, writes RFC 9457 `500 INTERNAL_ERROR` if headers aren't sent, and re-panics `http.ErrAbortHandler` |
| `middleware.CORS(cfg)` | Spec-safe CORS handling; never emits `Access-Control-Allow-Origin: *` alongside `Access-Control-Allow-Credentials: true`; returns `403` on disallowed preflight `OPTIONS` |

## Recommended Root Order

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
