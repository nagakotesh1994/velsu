package telemetry

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type recordingHook struct {
	starts atomic.Int64
	ends   atomic.Int64
	last   RequestInfo
	mu     sync.Mutex
}

func (h *recordingHook) OnRequestStart(ctx context.Context, method, route string) context.Context {
	h.starts.Add(1)
	return ctx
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
