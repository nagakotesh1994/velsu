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
