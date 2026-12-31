package telemetry

import (
	"context"
	"fmt"
	"log/slog"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nagakotesh1994/velsu/pkg/middleware"
	"github.com/nagakotesh1994/velsu/pkg/router"
)

type recordingHook struct {
	starts  atomic.Int64
	matches atomic.Int64
	ends    atomic.Int64
	matched string
	last    RequestInfo
	mu      sync.Mutex
}

func (h *recordingHook) OnRequestStart(ctx context.Context, method, route string) context.Context {
	h.starts.Add(1)
	return ctx
}

func (h *recordingHook) OnRouteMatched(ctx context.Context, route string) {
	h.matches.Add(1)
	h.mu.Lock()
	h.matched = route
	h.mu.Unlock()
}

func (h *recordingHook) OnRequestEnd(ctx context.Context, info RequestInfo) {
	h.ends.Add(1)
	h.mu.Lock()
	h.last = info
	h.mu.Unlock()
}

func TestCollectorMiddlewareAndMetricsHandler(t *testing.T) {
	hook := &recordingHook{}
	collector := New(hook, nil)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /items/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /fail", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("err"))
	})

	handler := collector.Middleware()(mux)

	for _, path := range []string{"/items/1", "/items/2", "/fail", "/unknown-123"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	}

	snap := collector.Snapshot()
	if snap.TotalRequests != 4 {
		t.Fatalf("got TotalRequests=%d, want 4", snap.TotalRequests)
	}
	if snap.TotalErrors != 1 {
		t.Fatalf("got TotalErrors=%d, want 1", snap.TotalErrors)
	}
	if snap.InFlight != 0 {
		t.Fatalf("got InFlight=%d, want 0", snap.InFlight)
	}
	if hook.starts.Load() != 4 || hook.ends.Load() != 4 {
		t.Fatalf("got hook starts=%d ends=%d, want 4/4", hook.starts.Load(), hook.ends.Load())
	}

	// Verify high-cardinality 404 path was bucketed as "unmatched".
	foundItems, foundUnmatched := false, false
	for _, rm := range snap.ByRoute {
		if rm.Route == "/items/{id}" && rm.Requests == 2 && rm.Status2xx == 2 {
			foundItems = true
		}
		if rm.Route == "unmatched" && rm.Requests == 1 && rm.Status4xx == 1 {
			foundUnmatched = true
		}
	}
	if !foundItems || !foundUnmatched {
		t.Fatalf("unexpected ByRoute metrics: %+v", snap.ByRoute)
	}

	// Verify Prometheus exposition output.
	metricsRec := httptest.NewRecorder()
	collector.MetricsHandler().ServeHTTP(metricsRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if metricsRec.Code != http.StatusOK {
		t.Fatalf("got status %d, want 200", metricsRec.Code)
	}
	if ct := metricsRec.Header().Get("Content-Type"); !strings.Contains(ct, "text/plain") {
		t.Fatalf("unexpected Content-Type %q", ct)
	}
	body := metricsRec.Body.String()
	for _, want := range []string{
		`velsu_http_requests_total{method="GET",route="/items/{id}"} 2`,
		`velsu_http_responses_total{method="GET",route="/fail",status_class="5xx"} 1`,
		`velsu_http_responses_total{method="GET",route="unmatched",status_class="4xx"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics output missing %q:\n%s", want, body)
		}
	}
}

func TestCollectorConcurrent(t *testing.T) {
	collector := New()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	h := collector.Middleware()(mux)

	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/ping", nil))
		}()
	}
	wg.Wait()

	if got := collector.Snapshot().TotalRequests; got != 64 {
		t.Fatalf("got TotalRequests=%d, want 64", got)
	}
}

func TestCollectorMethodCardinalityBounded(t *testing.T) {
	collector := New()
	mux := http.NewServeMux()
	mux.HandleFunc("/any", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	h := collector.Middleware()(mux)

	for i := 0; i < 50; i++ {
		method := fmt.Sprintf("CUSTOM_%d", i)
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, "/any", nil))
	}

	snap := collector.Snapshot()
	if snap.TotalRequests != 50 {
		t.Fatalf("got TotalRequests=%d, want 50", snap.TotalRequests)
	}
	if len(snap.ByRoute) != 1 {
		t.Fatalf("expected all 50 custom methods collapsed into 1 OTHER entry, got %d: %+v", len(snap.ByRoute), snap.ByRoute)
	}
	if snap.ByRoute[0].Method != "OTHER" || snap.ByRoute[0].Requests != 50 {
		t.Fatalf("unexpected OTHER metric entry: %+v", snap.ByRoute[0])
	}
}

func TestCollectorInformational1xxNotLatched(t *testing.T) {
	collector := New()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /hints", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusEarlyHints)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("ok"))
	})
	h := collector.Middleware()(mux)
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/hints", nil))

	snap := collector.Snapshot()
	if len(snap.ByRoute) != 1 || snap.ByRoute[0].Status2xx != 1 {
		t.Fatalf("expected 103 interim header not to prevent recording 201 2xx, got %+v", snap.ByRoute)
	}
}

func TestTelemetryRouteAcrossContextCloneAndMatchHook(t *testing.T) {
	// OBS-01 & OBS-02: canonical route identity must be delivered to
	// OnRouteMatched at dispatch and survive inner r.WithContext clones.
	hook := &recordingHook{}
	collector := New(hook)

	r := router.New()
	r.Use(
		collector.Middleware(),
		middleware.RequestID(), // clones request via r.WithContext(...)
	)
	var seenInHandler string
	r.Get("/users/{id}", func(w http.ResponseWriter, req *http.Request) {
		seenInHandler = middleware.RoutePatternFromContext(req.Context())
		w.WriteHeader(http.StatusOK)
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/users/abc-42", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d, want 200", rec.Code)
	}
	if seenInHandler != "/users/{id}" {
		t.Fatalf("expected handler scope route /users/{id}, got %q", seenInHandler)
	}
	hook.mu.Lock()
	matched, lastRoute := hook.matched, hook.last.Route
	hook.mu.Unlock()
	if hook.matches.Load() != 1 || matched != "/users/{id}" {
		t.Fatalf("expected OnRouteMatched(/users/{id}) once, got count=%d route=%q", hook.matches.Load(), matched)
	}
	if lastRoute != "/users/{id}" {
		t.Fatalf("expected OnRequestEnd route /users/{id}, got %q", lastRoute)
	}
	snap := collector.Snapshot()
	if len(snap.ByRoute) != 1 || snap.ByRoute[0].Route != "/users/{id}" {
		t.Fatalf("OBS-02 regression: expected /users/{id} in metrics, got %+v", snap.ByRoute)
	}
}

func TestTelemetryPanicAllOrders(t *testing.T) {
	// OBS-03: panics must be recorded accurately exactly once regardless of
	// whether Recover wraps Collector or Collector wraps Recover.
	silentLogger := slog.New(slog.NewTextHandler(io.Discard, nil))

	for _, order := range []string{"recover_outside", "collector_outside"} {
		t.Run(order, func(t *testing.T) {
			hook := &recordingHook{}
			collector := New(hook)
			r := router.New()
			if order == "recover_outside" {
				r.Use(middleware.Recover(silentLogger), collector.Middleware())
			} else {
				r.Use(collector.Middleware(), middleware.Recover(silentLogger))
			}
			r.Get("/boom", func(w http.ResponseWriter, req *http.Request) {
				panic("boom")
			})

			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/boom", nil))
			if rec.Code != http.StatusInternalServerError {
				t.Fatalf("got status %d, want 500", rec.Code)
			}
			snap := collector.Snapshot()
			if snap.TotalRequests != 1 || snap.TotalErrors != 1 || snap.InFlight != 0 {
				t.Fatalf("OBS-03 regression (%s): got requests=%d errors=%d inFlight=%d",
					order, snap.TotalRequests, snap.TotalErrors, snap.InFlight)
			}
			if hook.starts.Load() != 1 || hook.ends.Load() != 1 {
				t.Fatalf("expected hook start/end 1/1, got %d/%d", hook.starts.Load(), hook.ends.Load())
			}
			if len(snap.ByRoute) != 1 || snap.ByRoute[0].Status5xx != 1 || snap.ByRoute[0].Route != "/boom" {
				t.Fatalf("unexpected ByRoute: %+v", snap.ByRoute)
			}
		})
	}

	t.Run("ErrAbortHandler is re-panicked and still counted", func(t *testing.T) {
		collector := New()
		mux := http.NewServeMux()
		mux.HandleFunc("GET /abort", func(w http.ResponseWriter, req *http.Request) {
			panic(http.ErrAbortHandler)
		})
		h := collector.Middleware()(mux)
		var gotPanic any
		func() {
			defer func() { gotPanic = recover() }()
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/abort", nil))
		}()
		if gotPanic != http.ErrAbortHandler {
			t.Fatalf("expected ErrAbortHandler re-panicked, got %v", gotPanic)
		}
		if snap := collector.Snapshot(); snap.TotalRequests != 1 || snap.InFlight != 0 {
			t.Fatalf("unexpected abort snapshot: %+v", snap)
		}
	})
}

func TestTelemetryMCPMetricsExposition(t *testing.T) {
	// OBS-04: MCP tool metrics expose bounded outcomes separately from HTTP 2xx.
	c := New()
	c.RecordMCPToolStart()
	c.RecordMCPToolEnd("create_order", "ok", 10*time.Millisecond)
	c.RecordMCPToolStart()
	c.RecordMCPToolEnd("create_order", "internal", 25*time.Millisecond)
	c.RecordMCPToolStart()
	c.RecordMCPToolEnd("unknown", "unknown_tool", time.Millisecond)

	snap := c.Snapshot()
	if snap.MCPInFlight != 0 || snap.MCPTotalCalls != 3 || snap.MCPTotalErrors != 2 {
		t.Fatalf("unexpected MCP snapshot: %+v", snap)
	}
	rec := httptest.NewRecorder()
	c.MetricsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`velsu_mcp_tool_in_flight 0`,
		`velsu_mcp_tool_calls_total{tool="create_order",outcome="ok"} 1`,
		`velsu_mcp_tool_calls_total{tool="create_order",outcome="internal"} 1`,
		`velsu_mcp_tool_calls_total{tool="unknown",outcome="unknown_tool"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics output missing %q:\n%s", want, body)
		}
	}
}

type panickingHook struct{}

func (panickingHook) OnRequestStart(ctx context.Context, method, route string) context.Context {
	panic("hook start panic")
}
func (panickingHook) OnRouteMatched(ctx context.Context, route string) {
	panic("hook match panic")
}
func (panickingHook) OnRequestEnd(ctx context.Context, info RequestInfo) {
	panic("hook end panic")
}

func TestTelemetryHistogramCardinalityAndHookSafety(t *testing.T) {
	c := New(panickingHook{})
	c.SetMaxRouteSeries(2)

	r := router.New()
	r.Use(c.Middleware())
	for _, p := range []string{"/a", "/b", "/c"} {
		r.Get(p, func(w http.ResponseWriter, req *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("hello"))
		})
	}
	for _, p := range []string{"/a", "/b", "/c"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("route %s failed due to panicking hook: got %d", p, rec.Code)
		}
	}

	snap := c.Snapshot()
	if snap.DroppedSeries != 1 {
		t.Fatalf("expected 1 dropped/overflow series, got %d", snap.DroppedSeries)
	}
	rec := httptest.NewRecorder()
	c.MetricsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`velsu_http_response_bytes_total{method="GET",route="/a"} 5`,
		`velsu_http_request_duration_seconds_bucket{method="GET",route="/a",le="+Inf"} 1`,
		`velsu_http_request_duration_seconds_count{method="GET",route="/a"} 1`,
		`velsu_telemetry_dropped_series_total 1`,
		`route="overflow"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("metrics output missing %q:\n%s", want, body)
		}
	}
}
