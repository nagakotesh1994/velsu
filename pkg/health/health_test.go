package health

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestReadinessTransitionDuringCheck(t *testing.T) {
	for _, drain := range []bool{true, false} {
		r := New(nil)
		r.SetStarted(true)
		r.Register("db", true, 0, func(context.Context) error {
			if drain {
				r.MarkDraining()
			} else {
				r.SetStarted(false)
			}
			return nil
		})
		w := httptest.NewRecorder()
		r.ReadyHandler()(w, httptest.NewRequest("GET", "/readyz", nil))
		want := "starting"
		if drain {
			want = "draining"
		}
		if w.Code != 503 || !strings.Contains(w.Body.String(), want) {
			t.Errorf("want 503 %s, got %d %s", want, w.Code, w.Body)
		}
	}
}

func TestDuplicateCheckName(t *testing.T) {
	r := New(nil)
	check := func(context.Context) error { return nil }
	r.Register("db", true, 0, check)
	defer func() {
		if recover() == nil {
			t.Fatal("duplicate registration should panic")
		}
	}()
	r.Register("db", false, 0, check)
}

func TestHealthLifecycleAndDrain(t *testing.T) {
	silent := slog.New(slog.NewTextHandler(io.Discard, nil))
	reg := New(silent)

	// Before SetStarted(true): /livez=200, /startupz=503, /readyz=503.
	liveRec := httptest.NewRecorder()
	reg.LiveHandler()(liveRec, httptest.NewRequest(http.MethodGet, "/livez", nil))
	if liveRec.Code != http.StatusOK {
		t.Fatalf("livez got %d, want 200", liveRec.Code)
	}
	startRec := httptest.NewRecorder()
	reg.StartupHandler()(startRec, httptest.NewRequest(http.MethodGet, "/startupz", nil))
	if startRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("startupz before start got %d, want 503", startRec.Code)
	}
	readyRec := httptest.NewRecorder()
	reg.ReadyHandler()(readyRec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if readyRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz before start got %d, want 503", readyRec.Code)
	}

	// Register checks: optional fails, required succeeds -> still 200.
	reg.Register("optional_cache", false, time.Second, func(context.Context) error {
		return errors.New("secret-cache-password@internal")
	})
	reg.Register("db", true, time.Second, func(context.Context) error {
		return nil
	})
	reg.SetStarted(true)

	startOK := httptest.NewRecorder()
	reg.StartupHandler()(startOK, httptest.NewRequest(http.MethodGet, "/startupz", nil))
	if startOK.Code != http.StatusOK {
		t.Fatalf("startupz after start got %d, want 200", startOK.Code)
	}
	readyOK := httptest.NewRecorder()
	reg.ReadyHandler()(readyOK, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if readyOK.Code != http.StatusOK {
		t.Fatalf("readyz with only optional failure got %d, want 200", readyOK.Code)
	}
	// Secret error message must NEVER leak in HTTP response.
	if strings.Contains(readyOK.Body.String(), "secret-cache-password") {
		t.Fatalf("health response leaked internal error: %s", readyOK.Body.String())
	}

	// Required check panic -> sanitized 503.
	reg.Register("critical_panic", true, 50*time.Millisecond, func(context.Context) error {
		panic("boom-secret")
	})
	readyFail := httptest.NewRecorder()
	reg.ReadyHandler()(readyFail, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if readyFail.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz with required panic got %d, want 503", readyFail.Code)
	}
	if strings.Contains(readyFail.Body.String(), "boom-secret") {
		t.Fatalf("health response leaked panic message: %s", readyFail.Body.String())
	}
	var parsed Response
	if err := json.Unmarshal(readyFail.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if parsed.Status != "not_ready" || parsed.Checks["critical_panic"].Status != "unhealthy" {
		t.Fatalf("unexpected health response: %+v", parsed)
	}

	// Drain transitions /readyz to 503 while /livez remains 200.
	reg.MarkDraining()
	drainRec := httptest.NewRecorder()
	reg.ReadyHandler()(drainRec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if drainRec.Code != http.StatusServiceUnavailable || !strings.Contains(drainRec.Body.String(), "draining") {
		t.Fatalf("readyz while draining unexpected: code=%d body=%s", drainRec.Code, drainRec.Body.String())
	}
	liveAfter := httptest.NewRecorder()
	reg.LiveHandler()(liveAfter, httptest.NewRequest(http.MethodGet, "/livez", nil))
	if liveAfter.Code != http.StatusOK {
		t.Fatalf("livez while draining got %d, want 200", liveAfter.Code)
	}
}

func TestHealthDeadlineIgnoredAndLogRedaction(t *testing.T) {
	// H-02: callback that ignores ctx deadline and returns nil must still be unhealthy.
	// H-03: synthetic secret in callback error must appear in neither response nor logs.
	var logBuf strings.Builder
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	reg := New(logger)
	reg.SetStarted(true)

	reg.Register("slow_ignores_ctx", true, 20*time.Millisecond, func(context.Context) error {
		time.Sleep(45 * time.Millisecond)
		return nil
	})
	reg.Register("leaky_db", true, time.Second, func(context.Context) error {
		return errors.New("dial postgres://admin:SUPER_SECRET_PW@10.0.0.5:5432/prod failed")
	})

	rec := httptest.NewRecorder()
	reg.ReadyHandler()(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d body=%s", rec.Code, rec.Body.String())
	}

	var parsed Response
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if parsed.Checks["slow_ignores_ctx"].Status != "unhealthy" {
		t.Fatalf("H-02 regression: callback ignoring deadline reported %q, want unhealthy", parsed.Checks["slow_ignores_ctx"].Status)
	}
	if strings.Contains(rec.Body.String(), "SUPER_SECRET_PW") {
		t.Fatalf("H-03 regression: secret leaked in HTTP response: %s", rec.Body.String())
	}
	if strings.Contains(logBuf.String(), "SUPER_SECRET_PW") {
		t.Fatalf("H-03 regression: secret leaked in logs: %s", logBuf.String())
	}
	if !strings.Contains(logBuf.String(), `"reason":"timeout"`) || !strings.Contains(logBuf.String(), `"reason":"check_failed"`) {
		t.Fatalf("expected sanitized reason classifications in logs, got %s", logBuf.String())
	}
}
