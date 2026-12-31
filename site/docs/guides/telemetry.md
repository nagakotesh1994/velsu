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
app.Get("/metrics", metrics.MetricsHandler())
```

## Cardinality Safety

- **Route labels:** Uses `http.Request.Pattern` populated by `http.ServeMux` (retaining the derived request returned by `r.WithContext(ctx)`), falling back to `"unmatched"` for arbitrary 404 paths.
- **Method labels:** Standard HTTP methods (`GET`, `HEAD`, `POST`, `PUT`, `PATCH`, `DELETE`, `CONNECT`, `OPTIONS`, `TRACE`) are preserved; all unknown/custom methods collapse to `"OTHER"` to prevent memory exhaustion attacks.
- **HTTP 1xx safety:** Interim `1xx` statuses (except `101`) pass through without latching the final status code.

## Prometheus Text Format & Snapshots

- `metrics.MetricsHandler()` emits `text/plain; version=0.0.4; charset=utf-8` with `velsu_http_in_flight_requests`, `velsu_process_uptime_seconds`, `velsu_http_requests_total`, `velsu_http_request_duration_seconds_sum`, and `velsu_http_responses_total`.
- `metrics.Snapshot()` returns a deterministic sorted point-in-time struct for JSON endpoints or custom exporters.

## Custom Tracing / Metrics Hooks

Implement `telemetry.Hook` (`OnRequestStart` / `OnRequestEnd`) and pass it to `telemetry.New(myHook)`.
