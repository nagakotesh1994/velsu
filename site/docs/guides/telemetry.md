---
id: telemetry
title: Telemetry & Logging
---

`pkg/telemetry` provides lightweight, zero-dependency HTTP metrics and an optional `Hook` interface so downstream apps can plug in external observability backends without bloating core `go.mod`.

## Basic Setup

```go
metrics := telemetry.New()
app.Use(
	middleware.RequestID(),
	metrics.Middleware(),
	middleware.Logger(logger),
)
// Mount /metrics on a private admin listener or protected route in production.
app.Get("/metrics", metrics.MetricsHandler())
```

## Cardinality Safety & Lifecycle Guarantees

- **Shared canonical route scope:** `Collector.Middleware()` installs `middleware.WithRouteScope`, and `pkg/router` publishes the matched route template immediately on dispatch—so the exact route survives `r.WithContext(...)` clones (e.g., `RequestID`, auth middleware) and falls back to `http.Request.Pattern` or `"unmatched"` for 404s.
- **Method labels:** Standard HTTP methods (`GET`, `HEAD`, `POST`, `PUT`, `PATCH`, `DELETE`, `CONNECT`, `OPTIONS`, `TRACE`) are preserved; all unknown/custom methods collapse to `"OTHER"` to prevent memory exhaustion attacks.
- **Panic-order-independent accounting:** Request finalization runs inside `defer`, so panics are recorded accurately **exactly once** whether `Recover` wraps `Collector` or `Collector` wraps `Recover` (while still re-panicking `http.ErrAbortHandler` per `net/http` semantics).
- **MCP application-layer metrics:** Pass `metrics` as `mcp.Config.Observer` so HTTP `200` responses containing `isError: true` or JSON-RPC errors are tracked separately under bounded outcomes (`ok`, `invalid`, `denied`, `canceled`, `timeout`, `unknown_tool`, `internal`), collapsing unknown tool names to `"unknown"`.
- **HTTP 1xx safety:** Interim `1xx` statuses (except `101`) pass through without latching the final status code.

## Prometheus Text Format & Snapshots

- `metrics.MetricsHandler()` emits `text/plain; version=0.0.4; charset=utf-8` with:
  - `velsu_http_in_flight_requests`, `velsu_process_uptime_seconds`, `velsu_telemetry_dropped_series_total`
  - `velsu_http_requests_total`, `velsu_http_response_bytes_total`, `velsu_http_responses_total`
  - `velsu_http_request_duration_seconds` histogram (`_bucket{le=...}`, `_sum`, `_count`)
  - `velsu_mcp_tool_in_flight`, `velsu_mcp_tool_calls_total`, `velsu_mcp_tool_duration_seconds_sum`
  - `velsu_db_pool_*` gauges/counters when `metrics.RegisterDBStats("primary", db)` is registered
- `metrics.SetMaxRouteSeries(n)` caps distinct `(method, route)` series (default `500`), collapsing excess routes into `"overflow"`.
- `metrics.Snapshot()` returns a deterministic sorted point-in-time struct for JSON endpoints or custom exporters.

## Health Probes (`pkg/health`)

`health.New(logger)` exposes zero-dependency `LiveHandler()` (`/livez`), `StartupHandler()` (`/startupz`), and `ReadyHandler()` (`/readyz`) with bounded per-check timeouts, `SetStarted(true)`, `MarkDraining()`, panic recovery, and sanitized JSON (no DSNs or internal errors leaked).

Use a unique name for each check. Registering the same name twice panics. If draining starts or startup resets during a dependency check, the probe returns HTTP 503.

## Custom Tracing / Metrics Hooks

Implement `telemetry.Hook` (`OnRequestStart` / `OnRequestEnd`)—and optionally `telemetry.RouteMatchHook` (`OnRouteMatched`) to receive the canonical route pattern as soon as the router selects a route—and pass it to `telemetry.New(myHook)`. Panics inside hooks are recovered safely so observability never breaks application responses.
