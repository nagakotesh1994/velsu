// Package telemetry provides lightweight, zero-dependency HTTP metrics and
// optional observability hooks (for plugging in OpenTelemetry, Prometheus, etc.
// without adding external dependencies to Velsu core).
package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nagakotesh1994/velsu/pkg/middleware"
)

// RequestInfo describes a completed HTTP request passed to Hooks.
type RequestInfo struct {
	Method   string
	Route    string
	Status   int
	Bytes    int
	Duration time.Duration
}

// Hook allows downstream applications to integrate external tracing or metrics
// backends (such as OpenTelemetry) without introducing dependencies into Velsu.
type Hook interface {
	OnRequestStart(ctx context.Context, method, route string) context.Context
	OnRequestEnd(ctx context.Context, info RequestInfo)
}

// RouteMetrics holds aggregated counters for a single method + route pattern.
type RouteMetrics struct {
	Method        string  `json:"method"`
	Route         string  `json:"route"`
	Requests      uint64  `json:"requests"`
	Errors        uint64  `json:"errors"` // status >= 500
	TotalBytes    uint64  `json:"total_bytes"`
	TotalDuration float64 `json:"total_duration_seconds"`
	Status2xx     uint64  `json:"status_2xx"`
	Status3xx     uint64  `json:"status_3xx"`
	Status4xx     uint64  `json:"status_4xx"`
	Status5xx     uint64  `json:"status_5xx"`
}

// Snapshot is a point-in-time copy of collected HTTP metrics.
type Snapshot struct {
	UptimeSeconds float64        `json:"uptime_seconds"`
	InFlight      int64          `json:"in_flight"`
	TotalRequests uint64         `json:"total_requests"`
	TotalErrors   uint64         `json:"total_errors"`
	ByRoute       []RouteMetrics `json:"by_route"`
}

type routeKey struct {
	method string
	route  string
}

type routeCounter struct {
	requests  atomic.Uint64
	errors    atomic.Uint64
	bytes     atomic.Uint64
	durNanos  atomic.Uint64
	status2xx atomic.Uint64
	status3xx atomic.Uint64
	status4xx atomic.Uint64
	status5xx atomic.Uint64
}

// Collector tracks HTTP request counts, status classes, byte volume, and latency.
type Collector struct {
	startedAt     time.Time
	inFlight      atomic.Int64
	totalRequests atomic.Uint64
	totalErrors   atomic.Uint64

	mu     sync.RWMutex
	routes map[routeKey]*routeCounter
	hooks  []Hook
}

// New creates a new metrics Collector with optional tracing/metrics Hooks.
func New(hooks ...Hook) *Collector {
	filtered := make([]Hook, 0, len(hooks))
	for _, h := range hooks {
		if h != nil {
			filtered = append(filtered, h)
		}
	}
	return &Collector{
		startedAt: time.Now(),
		routes:    make(map[routeKey]*routeCounter),
		hooks:     filtered,
	}
}

// Middleware returns HTTP middleware that records metrics and invokes any
// configured Hooks for each request.
// Route labels use http.Request.Pattern (Go 1.23+) with an "unmatched" fallback
// to prevent unbounded label cardinality from arbitrary 404 paths.
func (c *Collector) Middleware() middleware.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			c.inFlight.Add(1)
			defer c.inFlight.Add(-1)

			ctx := r.Context()
			method := normalizeMethod(r.Method)
			initialRoute := normalizeRoute(r)
			for _, h := range c.hooks {
				ctx = h.OnRequestStart(ctx, method, initialRoute)
			}

			sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
			// Retain the derived *http.Request so r.Pattern populated by ServeMux
			// is visible after next.ServeHTTP returns.
			req := r.WithContext(ctx)
			next.ServeHTTP(sw, req)

			dur := time.Since(start)
			route := normalizeRoute(req)

			c.record(method, route, sw.status, sw.bytes, dur)

			info := RequestInfo{
				Method:   method,
				Route:    route,
				Status:   sw.status,
				Bytes:    sw.bytes,
				Duration: dur,
			}
			for _, h := range c.hooks {
				h.OnRequestEnd(ctx, info)
			}
		})
	}
}

func (c *Collector) record(method, route string, status, nbytes int, dur time.Duration) {
	c.totalRequests.Add(1)
	if status >= http.StatusInternalServerError {
		c.totalErrors.Add(1)
	}

	key := routeKey{method: method, route: route}
	rc := c.getOrCreateCounter(key)
	rc.requests.Add(1)
	if nbytes > 0 {
		rc.bytes.Add(uint64(nbytes))
	}
	if dur > 0 {
		rc.durNanos.Add(uint64(dur.Nanoseconds()))
	}

	switch {
	case status >= 500:
		rc.errors.Add(1)
		rc.status5xx.Add(1)
	case status >= 400:
		rc.status4xx.Add(1)
	case status >= 300:
		rc.status3xx.Add(1)
	case status >= 200:
		rc.status2xx.Add(1)
	}
}

func (c *Collector) getOrCreateCounter(key routeKey) *routeCounter {
	c.mu.RLock()
	rc, ok := c.routes[key]
	c.mu.RUnlock()
	if ok {
		return rc
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if rc, ok = c.routes[key]; ok {
		return rc
	}
	rc = &routeCounter{}
	c.routes[key] = rc
	return rc
}

// Snapshot returns a deterministic point-in-time snapshot of collected metrics.
func (c *Collector) Snapshot() Snapshot {
	c.mu.RLock()
	byRoute := make([]RouteMetrics, 0, len(c.routes))
	for k, rc := range c.routes {
		byRoute = append(byRoute, RouteMetrics{
			Method:        k.method,
			Route:         k.route,
			Requests:      rc.requests.Load(),
			Errors:        rc.errors.Load(),
			TotalBytes:    rc.bytes.Load(),
			TotalDuration: time.Duration(rc.durNanos.Load()).Seconds(),
			Status2xx:     rc.status2xx.Load(),
			Status3xx:     rc.status3xx.Load(),
			Status4xx:     rc.status4xx.Load(),
			Status5xx:     rc.status5xx.Load(),
		})
	}
	c.mu.RUnlock()

	slices.SortFunc(byRoute, func(a, b RouteMetrics) int {
		if cmp := strings.Compare(a.Route, b.Route); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Method, b.Method)
	})

	return Snapshot{
		UptimeSeconds: time.Since(c.startedAt).Seconds(),
		InFlight:      c.inFlight.Load(),
		TotalRequests: c.totalRequests.Load(),
		TotalErrors:   c.totalErrors.Load(),
		ByRoute:       byRoute,
	}
}

// MetricsHandler returns an http.HandlerFunc exposing collected metrics in the
// Prometheus text exposition format (0.0.4).
func (c *Collector) MetricsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		snap := c.Snapshot()

		var b strings.Builder
		b.WriteString("# HELP velsu_http_in_flight_requests Current number of in-flight HTTP requests.\n")
		b.WriteString("# TYPE velsu_http_in_flight_requests gauge\n")
		fmt.Fprintf(&b, "velsu_http_in_flight_requests %d\n", snap.InFlight)

		b.WriteString("# HELP velsu_process_uptime_seconds Collector uptime in seconds.\n")
		b.WriteString("# TYPE velsu_process_uptime_seconds gauge\n")
		fmt.Fprintf(&b, "velsu_process_uptime_seconds %.3f\n", snap.UptimeSeconds)

		b.WriteString("# HELP velsu_http_requests_total Total HTTP requests handled.\n")
		b.WriteString("# TYPE velsu_http_requests_total counter\n")
		for _, rm := range snap.ByRoute {
			method := escapePromLabel(rm.Method)
			route := escapePromLabel(rm.Route)
			fmt.Fprintf(&b, "velsu_http_requests_total{method=%q,route=%q} %d\n", method, route, rm.Requests)
		}

		b.WriteString("# HELP velsu_http_request_duration_seconds_sum Cumulative request duration in seconds.\n")
		b.WriteString("# TYPE velsu_http_request_duration_seconds_sum counter\n")
		for _, rm := range snap.ByRoute {
			method := escapePromLabel(rm.Method)
			route := escapePromLabel(rm.Route)
			fmt.Fprintf(&b, "velsu_http_request_duration_seconds_sum{method=%q,route=%q} %.6f\n", method, route, rm.TotalDuration)
		}

		b.WriteString("# HELP velsu_http_responses_total Total HTTP responses grouped by status class.\n")
		b.WriteString("# TYPE velsu_http_responses_total counter\n")
		for _, rm := range snap.ByRoute {
			method := escapePromLabel(rm.Method)
			route := escapePromLabel(rm.Route)
			classes := []struct {
				class string
				count uint64
			}{
				{"2xx", rm.Status2xx},
				{"3xx", rm.Status3xx},
				{"4xx", rm.Status4xx},
				{"5xx", rm.Status5xx},
			}
			for _, cls := range classes {
				if cls.count == 0 {
					continue
				}
				fmt.Fprintf(&b, "velsu_http_responses_total{method=%q,route=%q,status_class=%q} %d\n", method, route, cls.class, cls.count)
			}
		}

		body := []byte(b.String())
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write(body); err != nil {
			slog.Default().ErrorContext(r.Context(), "failed to write telemetry metrics response", slog.Any("error", err))
		}
	}
}

func normalizeMethod(method string) string {
	switch method {
	case http.MethodGet,
		http.MethodHead,
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
		http.MethodConnect,
		http.MethodOptions,
		http.MethodTrace:
		return method
	default:
		return "OTHER"
	}
}

func normalizeRoute(r *http.Request) string {
	if r.Pattern != "" {
		// Strip optional leading HTTP method from ServeMux pattern.
		if _, path, ok := strings.Cut(r.Pattern, " "); ok {
			return strings.TrimSpace(path)
		}
		return r.Pattern
	}
	return "unmatched"
}

func escapePromLabel(s string) string {
	s = strings.ReplaceAll(s, "\n", "")
	s = strings.ReplaceAll(s, "\r", "")
	return s
}

type statusWriter struct {
	http.ResponseWriter
	status      int
	bytes       int
	wroteHeader bool
}

func (w *statusWriter) WriteHeader(code int) {
	if w.wroteHeader {
		return
	}
	// Pass through interim HTTP 1xx informational responses (except 101 Switching
	// Protocols) without latching the final response status code.
	if code >= 100 && code < 200 && code != http.StatusSwitchingProtocols {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.status = code
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(p []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(p)
	w.bytes += n
	return n, err
}

func (w *statusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
