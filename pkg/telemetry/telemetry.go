// Package telemetry provides lightweight, zero-dependency HTTP and MCP metrics,
// latency histograms, database/sql pool stats, and optional observability hooks
// (for plugging in OpenTelemetry, Prometheus, etc. without adding external
// dependencies to Velsu core).
package telemetry

import (
	"context"
	"database/sql"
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

const defaultMaxRouteSeries = 500

// defaultDurationBuckets defines fixed cumulative histogram upper bounds in
// seconds (OBS-05).
var defaultDurationBuckets = []float64{
	0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10,
}

// RequestInfo describes a completed HTTP request passed to Hooks.
type RequestInfo struct {
	Method   string
	Route    string
	Status   int
	Bytes    int
	Duration time.Duration
	Panicked bool
}

// Hook allows downstream applications to integrate external tracing or metrics
// backends (such as OpenTelemetry) without introducing dependencies into Velsu.
// Hooks should be fast and non-blocking; panics inside hooks are recovered so
// observability never breaks application responses (OBS-09).
type Hook interface {
	OnRequestStart(ctx context.Context, method, route string) context.Context
	OnRequestEnd(ctx context.Context, info RequestInfo)
}

// RouteMatchHook is optionally implemented by Hooks that want to receive the
// canonical route template immediately when the router selects a route (OBS-01).
type RouteMatchHook interface {
	OnRouteMatched(ctx context.Context, route string)
}

// RouteMetrics holds aggregated counters and histogram buckets for a single
// method + route pattern.
type RouteMetrics struct {
	Method        string   `json:"method"`
	Route         string   `json:"route"`
	Requests      uint64   `json:"requests"`
	Errors        uint64   `json:"errors"` // status >= 500 or recovered panic
	TotalBytes    uint64   `json:"total_bytes"`
	TotalDuration float64  `json:"total_duration_seconds"`
	Status2xx     uint64   `json:"status_2xx"`
	Status3xx     uint64   `json:"status_3xx"`
	Status4xx     uint64   `json:"status_4xx"`
	Status5xx     uint64   `json:"status_5xx"`
	BucketCounts  []uint64 `json:"duration_bucket_counts,omitempty"` // non-cumulative per-bucket counts aligned with DurationBuckets
}

// MCPToolMetrics holds aggregated application-layer counters for a single
// registered MCP tool + bounded outcome (OBS-04).
type MCPToolMetrics struct {
	Tool          string  `json:"tool"`
	Outcome       string  `json:"outcome"`
	Calls         uint64  `json:"calls"`
	TotalDuration float64 `json:"total_duration_seconds"`
}

// DBPoolMetrics holds point-in-time database/sql connection pool statistics (OBS-11).
type DBPoolMetrics struct {
	Name            string  `json:"name"`
	OpenConnections int     `json:"open_connections"`
	InUse           int     `json:"in_use"`
	Idle            int     `json:"idle"`
	WaitCount       int64   `json:"wait_count"`
	WaitDurationSec float64 `json:"wait_duration_seconds"`
}

// Snapshot is a point-in-time copy of collected HTTP, MCP, and DB pool metrics.
type Snapshot struct {
	UptimeSeconds   float64          `json:"uptime_seconds"`
	InFlight        int64            `json:"in_flight"`
	TotalRequests   uint64           `json:"total_requests"`
	TotalErrors     uint64           `json:"total_errors"`
	DroppedSeries   uint64           `json:"dropped_series"`
	DurationBuckets []float64        `json:"duration_buckets_seconds"`
	ByRoute         []RouteMetrics   `json:"by_route"`
	MCPInFlight     int64            `json:"mcp_in_flight"`
	MCPTotalCalls   uint64           `json:"mcp_total_calls"`
	MCPTotalErrors  uint64           `json:"mcp_total_errors"`
	MCPByTool       []MCPToolMetrics `json:"mcp_by_tool,omitempty"`
	DBPools         []DBPoolMetrics  `json:"db_pools,omitempty"`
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
	buckets   []atomic.Uint64 // len == len(defaultDurationBuckets)+1 (+Inf)
}

type mcpToolKey struct {
	tool    string
	outcome string
}

type mcpToolCounter struct {
	calls    atomic.Uint64
	durNanos atomic.Uint64
}

type registeredDB struct {
	name string
	db   *sql.DB
}

// Collector tracks HTTP request counts, status classes, byte volume, latency
// histograms, MCP tool outcomes, and optional database/sql pool stats.
type Collector struct {
	startedAt      time.Time
	inFlight       atomic.Int64
	totalRequests  atomic.Uint64
	totalErrors    atomic.Uint64
	droppedSeries  atomic.Uint64
	maxRouteSeries int

	mcpInFlight    atomic.Int64
	mcpTotalCalls  atomic.Uint64
	mcpTotalErrors atomic.Uint64

	mu       sync.RWMutex
	routes   map[routeKey]*routeCounter
	mcpTools map[mcpToolKey]*mcpToolCounter
	dbs      []registeredDB
	hooks    []Hook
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
		startedAt:      time.Now(),
		maxRouteSeries: defaultMaxRouteSeries,
		routes:         make(map[routeKey]*routeCounter),
		mcpTools:       make(map[mcpToolKey]*mcpToolCounter),
		hooks:          filtered,
	}
}

// RegisterDBStats registers a *sql.DB so its pool stats are exported in
// Snapshot() and MetricsHandler() using only stdlib database/sql (OBS-11).
func (c *Collector) RegisterDBStats(name string, db *sql.DB) {
	if name == "" || db == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dbs = append(c.dbs, registeredDB{name: name, db: db})
}

// SetMaxRouteSeries overrides the maximum distinct (method, route) series kept
// before collapsing additional routes into "overflow" (OBS-10).
func (c *Collector) SetMaxRouteSeries(max int) {
	if max <= 0 {
		return
	}
	c.mu.Lock()
	c.maxRouteSeries = max
	c.mu.Unlock()
}

// Middleware returns HTTP middleware that records metrics and invokes any
// configured Hooks for each request.
// Route labels prefer the router-published canonical pattern stored in a shared
// request scope (surviving r.WithContext clones, OBS-02), falling back to
// http.Request.Pattern and then "unmatched". Finalization runs in defer so
// panics are accounted for exactly once regardless of Recover middleware order (OBS-03).
func (c *Collector) Middleware() middleware.Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			c.inFlight.Add(1)

			ctx := r.Context()
			method := normalizeMethod(r.Method)
			initialRoute := normalizeRoute(r)
			if scoped := middleware.RoutePatternFromContext(ctx); scoped != "" {
				initialRoute = scoped
			}
			for _, h := range c.hooks {
				ctx = callHookStartSafely(h, ctx, method, initialRoute)
			}

			var hasMatchHooks bool
			for _, h := range c.hooks {
				if _, ok := h.(RouteMatchHook); ok {
					hasMatchHooks = true
					break
				}
			}
			var onMatch func(route string)
			if hasMatchHooks {
				onMatch = func(route string) {
					for _, h := range c.hooks {
						if mh, ok := h.(RouteMatchHook); ok {
							callHookMatchSafely(mh, ctx, route)
						}
					}
				}
			}
			ctx = middleware.WithRouteScope(ctx, onMatch)

			sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
			// Retain the derived *http.Request so r.Pattern populated by ServeMux
			// is visible as a fallback when Velsu's router isn't used.
			req := r.WithContext(ctx)

			var panicked bool
			defer func() {
				rec := recover()
				if rec != nil {
					panicked = true
				}
				dur := time.Since(start)
				route := middleware.RoutePatternFromContext(ctx)
				if route == "" {
					route = normalizeRoute(req)
				}
				status := sw.status
				if panicked && !sw.wroteHeader && rec != http.ErrAbortHandler {
					status = http.StatusInternalServerError
				}
				c.inFlight.Add(-1)
				c.record(method, route, status, sw.bytes, dur, panicked && rec != http.ErrAbortHandler)

				info := RequestInfo{
					Method:   method,
					Route:    route,
					Status:   status,
					Bytes:    sw.bytes,
					Duration: dur,
					Panicked: panicked,
				}
				for _, h := range c.hooks {
					callHookEndSafely(h, ctx, info)
				}
				if rec != nil {
					panic(rec)
				}
			}()

			next.ServeHTTP(sw, req)
		})
	}
}

func callHookStartSafely(h Hook, ctx context.Context, method, route string) (out context.Context) {
	out = ctx
	defer func() {
		if rec := recover(); rec != nil {
			slog.Default().ErrorContext(ctx, "telemetry hook OnRequestStart panicked", slog.Any("panic", rec))
		}
	}()
	if next := h.OnRequestStart(ctx, method, route); next != nil {
		out = next
	}
	return out
}

func callHookMatchSafely(h RouteMatchHook, ctx context.Context, route string) {
	defer func() {
		if rec := recover(); rec != nil {
			slog.Default().ErrorContext(ctx, "telemetry hook OnRouteMatched panicked", slog.Any("panic", rec))
		}
	}()
	h.OnRouteMatched(ctx, route)
}

func callHookEndSafely(h Hook, ctx context.Context, info RequestInfo) {
	defer func() {
		if rec := recover(); rec != nil {
			slog.Default().ErrorContext(ctx, "telemetry hook OnRequestEnd panicked", slog.Any("panic", rec))
		}
	}()
	h.OnRequestEnd(ctx, info)
}

// RecordMCPToolStart marks the beginning of an MCP tool invocation.
func (c *Collector) RecordMCPToolStart() {
	c.mcpInFlight.Add(1)
}

// RecordMCPToolEnd records the completion of an MCP tool invocation using a
// bounded outcome taxonomy so HTTP 200 responses carrying tool errors (isError:true)
// are accurately tracked as application-layer failures (OBS-04).
func (c *Collector) RecordMCPToolEnd(tool, outcome string, dur time.Duration) {
	c.mcpInFlight.Add(-1)
	normTool := strings.TrimSpace(tool)
	if normTool == "" {
		normTool = "unknown"
	}
	normOutcome := normalizeMCPOutcome(outcome)

	c.mcpTotalCalls.Add(1)
	if normOutcome != "ok" {
		c.mcpTotalErrors.Add(1)
	}

	key := mcpToolKey{tool: normTool, outcome: normOutcome}
	tc := c.getOrCreateMCPCounter(key)
	tc.calls.Add(1)
	if dur > 0 {
		tc.durNanos.Add(uint64(dur.Nanoseconds()))
	}
}

func normalizeMCPOutcome(outcome string) string {
	switch outcome {
	case "ok", "invalid", "denied", "canceled", "timeout", "unknown_tool", "internal":
		return outcome
	default:
		return "internal"
	}
}

func (c *Collector) record(method, route string, status, nbytes int, dur time.Duration, forceError bool) {
	c.totalRequests.Add(1)
	isErr := status >= http.StatusInternalServerError || forceError
	if isErr {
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
	sec := dur.Seconds()
	if sec < 0 {
		sec = 0
	}
	idx := len(defaultDurationBuckets)
	for i, bound := range defaultDurationBuckets {
		if sec <= bound {
			idx = i
			break
		}
	}
	rc.buckets[idx].Add(1)

	if isErr {
		rc.errors.Add(1)
	}

	switch {
	case status >= 500:
		rc.status5xx.Add(1)
	case status >= 400:
		rc.status4xx.Add(1)
	case status >= 300:
		rc.status3xx.Add(1)
	case status >= 200:
		rc.status2xx.Add(1)
	}
}

func newRouteCounter() *routeCounter {
	return &routeCounter{
		buckets: make([]atomic.Uint64, len(defaultDurationBuckets)+1),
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
	if len(c.routes) >= c.maxRouteSeries {
		c.droppedSeries.Add(1)
		overflow := routeKey{method: key.method, route: "overflow"}
		if existing, exists := c.routes[overflow]; exists {
			return existing
		}
		rc = newRouteCounter()
		c.routes[overflow] = rc
		return rc
	}
	rc = newRouteCounter()
	c.routes[key] = rc
	return rc
}

func (c *Collector) getOrCreateMCPCounter(key mcpToolKey) *mcpToolCounter {
	c.mu.RLock()
	tc, ok := c.mcpTools[key]
	c.mu.RUnlock()
	if ok {
		return tc
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if tc, ok = c.mcpTools[key]; ok {
		return tc
	}
	tc = &mcpToolCounter{}
	c.mcpTools[key] = tc
	return tc
}

// Snapshot returns a deterministic point-in-time snapshot of collected metrics.
func (c *Collector) Snapshot() Snapshot {
	c.mu.RLock()
	byRoute := make([]RouteMetrics, 0, len(c.routes))
	for k, rc := range c.routes {
		bCounts := make([]uint64, len(rc.buckets))
		for i := range rc.buckets {
			bCounts[i] = rc.buckets[i].Load()
		}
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
			BucketCounts:  bCounts,
		})
	}
	mcpByTool := make([]MCPToolMetrics, 0, len(c.mcpTools))
	for k, tc := range c.mcpTools {
		mcpByTool = append(mcpByTool, MCPToolMetrics{
			Tool:          k.tool,
			Outcome:       k.outcome,
			Calls:         tc.calls.Load(),
			TotalDuration: time.Duration(tc.durNanos.Load()).Seconds(),
		})
	}
	dbs := slices.Clone(c.dbs)
	c.mu.RUnlock()

	dbPools := make([]DBPoolMetrics, 0, len(dbs))
	for _, entry := range dbs {
		st := entry.db.Stats()
		dbPools = append(dbPools, DBPoolMetrics{
			Name:            entry.name,
			OpenConnections: st.OpenConnections,
			InUse:           st.InUse,
			Idle:            st.Idle,
			WaitCount:       st.WaitCount,
			WaitDurationSec: st.WaitDuration.Seconds(),
		})
	}

	slices.SortFunc(byRoute, func(a, b RouteMetrics) int {
		if cmp := strings.Compare(a.Route, b.Route); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Method, b.Method)
	})
	slices.SortFunc(mcpByTool, func(a, b MCPToolMetrics) int {
		if cmp := strings.Compare(a.Tool, b.Tool); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.Outcome, b.Outcome)
	})

	return Snapshot{
		UptimeSeconds:   time.Since(c.startedAt).Seconds(),
		InFlight:        c.inFlight.Load(),
		TotalRequests:   c.totalRequests.Load(),
		TotalErrors:     c.totalErrors.Load(),
		DroppedSeries:   c.droppedSeries.Load(),
		DurationBuckets: slices.Clone(defaultDurationBuckets),
		ByRoute:         byRoute,
		MCPInFlight:     c.mcpInFlight.Load(),
		MCPTotalCalls:   c.mcpTotalCalls.Load(),
		MCPTotalErrors:  c.mcpTotalErrors.Load(),
		MCPByTool:       mcpByTool,
		DBPools:         dbPools,
	}
}

// MetricsHandler returns an http.HandlerFunc exposing collected metrics in the
// Prometheus text exposition format (0.0.4). Mount on a private admin listener
// or protected route in production.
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

		b.WriteString("# HELP velsu_telemetry_dropped_series_total Route series collapsed into overflow due to cardinality budget.\n")
		b.WriteString("# TYPE velsu_telemetry_dropped_series_total counter\n")
		fmt.Fprintf(&b, "velsu_telemetry_dropped_series_total %d\n", snap.DroppedSeries)

		b.WriteString("# HELP velsu_http_requests_total Total HTTP requests handled.\n")
		b.WriteString("# TYPE velsu_http_requests_total counter\n")
		for _, rm := range snap.ByRoute {
			method := escapePromLabel(rm.Method)
			route := escapePromLabel(rm.Route)
			fmt.Fprintf(&b, "velsu_http_requests_total{method=%q,route=%q} %d\n", method, route, rm.Requests)
		}

		b.WriteString("# HELP velsu_http_response_bytes_total Total HTTP response bytes written.\n")
		b.WriteString("# TYPE velsu_http_response_bytes_total counter\n")
		for _, rm := range snap.ByRoute {
			method := escapePromLabel(rm.Method)
			route := escapePromLabel(rm.Route)
			fmt.Fprintf(&b, "velsu_http_response_bytes_total{method=%q,route=%q} %d\n", method, route, rm.TotalBytes)
		}

		b.WriteString("# HELP velsu_http_request_duration_seconds HTTP request duration histogram in seconds.\n")
		b.WriteString("# TYPE velsu_http_request_duration_seconds histogram\n")
		for _, rm := range snap.ByRoute {
			method := escapePromLabel(rm.Method)
			route := escapePromLabel(rm.Route)
			var cumulative uint64
			for i, bound := range snap.DurationBuckets {
				if i < len(rm.BucketCounts) {
					cumulative += rm.BucketCounts[i]
				}
				fmt.Fprintf(&b, "velsu_http_request_duration_seconds_bucket{method=%q,route=%q,le=%q} %d\n",
					method, route, strconv.FormatFloat(bound, 'f', -1, 64), cumulative)
			}
			if len(rm.BucketCounts) > len(snap.DurationBuckets) {
				cumulative += rm.BucketCounts[len(snap.DurationBuckets)]
			}
			fmt.Fprintf(&b, "velsu_http_request_duration_seconds_bucket{method=%q,route=%q,le=\"+Inf\"} %d\n", method, route, cumulative)
			fmt.Fprintf(&b, "velsu_http_request_duration_seconds_sum{method=%q,route=%q} %.6f\n", method, route, rm.TotalDuration)
			fmt.Fprintf(&b, "velsu_http_request_duration_seconds_count{method=%q,route=%q} %d\n", method, route, cumulative)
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

		b.WriteString("# HELP velsu_mcp_tool_in_flight Current number of in-flight MCP tool invocations.\n")
		b.WriteString("# TYPE velsu_mcp_tool_in_flight gauge\n")
		fmt.Fprintf(&b, "velsu_mcp_tool_in_flight %d\n", snap.MCPInFlight)

		b.WriteString("# HELP velsu_mcp_tool_calls_total Total MCP tool invocations grouped by bounded outcome.\n")
		b.WriteString("# TYPE velsu_mcp_tool_calls_total counter\n")
		for _, tm := range snap.MCPByTool {
			fmt.Fprintf(&b, "velsu_mcp_tool_calls_total{tool=%q,outcome=%q} %d\n",
				escapePromLabel(tm.Tool), escapePromLabel(tm.Outcome), tm.Calls)
		}

		b.WriteString("# HELP velsu_mcp_tool_duration_seconds_sum Cumulative MCP tool duration in seconds.\n")
		b.WriteString("# TYPE velsu_mcp_tool_duration_seconds_sum counter\n")
		for _, tm := range snap.MCPByTool {
			fmt.Fprintf(&b, "velsu_mcp_tool_duration_seconds_sum{tool=%q,outcome=%q} %.6f\n",
				escapePromLabel(tm.Tool), escapePromLabel(tm.Outcome), tm.TotalDuration)
		}

		if len(snap.DBPools) > 0 {
			b.WriteString("# HELP velsu_db_pool_open_connections Number of established database/sql connections.\n")
			b.WriteString("# TYPE velsu_db_pool_open_connections gauge\n")
			for _, dp := range snap.DBPools {
				fmt.Fprintf(&b, "velsu_db_pool_open_connections{pool=%q} %d\n", escapePromLabel(dp.Name), dp.OpenConnections)
			}
			b.WriteString("# HELP velsu_db_pool_in_use_connections Number of database/sql connections currently in use.\n")
			b.WriteString("# TYPE velsu_db_pool_in_use_connections gauge\n")
			for _, dp := range snap.DBPools {
				fmt.Fprintf(&b, "velsu_db_pool_in_use_connections{pool=%q} %d\n", escapePromLabel(dp.Name), dp.InUse)
			}
			b.WriteString("# HELP velsu_db_pool_idle_connections Number of idle database/sql connections.\n")
			b.WriteString("# TYPE velsu_db_pool_idle_connections gauge\n")
			for _, dp := range snap.DBPools {
				fmt.Fprintf(&b, "velsu_db_pool_idle_connections{pool=%q} %d\n", escapePromLabel(dp.Name), dp.Idle)
			}
			b.WriteString("# HELP velsu_db_pool_wait_count_total Total number of connections waited for.\n")
			b.WriteString("# TYPE velsu_db_pool_wait_count_total counter\n")
			for _, dp := range snap.DBPools {
				fmt.Fprintf(&b, "velsu_db_pool_wait_count_total{pool=%q} %d\n", escapePromLabel(dp.Name), dp.WaitCount)
			}
			b.WriteString("# HELP velsu_db_pool_wait_duration_seconds_total Total time blocked waiting for a new connection.\n")
			b.WriteString("# TYPE velsu_db_pool_wait_duration_seconds_total counter\n")
			for _, dp := range snap.DBPools {
				fmt.Fprintf(&b, "velsu_db_pool_wait_duration_seconds_total{pool=%q} %.6f\n", escapePromLabel(dp.Name), dp.WaitDurationSec)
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
