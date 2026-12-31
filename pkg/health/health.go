// Package health provides zero-dependency liveness, readiness, and startup
// HTTP probes with bounded per-check timeouts, drain transitions, and sanitized
// JSON responses and logs (never leaking DSNs, stack traces, or credentials).
package health

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const defaultCheckTimeout = 2 * time.Second

// CheckFunc evaluates the health of a single dependency. Implementations MUST
// cooperate with ctx cancellation and deadlines (blocking callbacks that ignore
// ctx cannot be forcibly terminated without risking goroutine leaks). Return nil
// only when the dependency is healthy before ctx expires (H-02).
type CheckFunc func(ctx context.Context) error

type registeredCheck struct {
	name     string
	required bool
	fn       CheckFunc
	timeout  time.Duration
}

// CheckStatus reports the sanitized state of one check.
type CheckStatus struct {
	Status     string  `json:"status"`
	Required   bool    `json:"required"`
	DurationMs float64 `json:"duration_ms"`
}

// Response is the sanitized JSON payload emitted by health handlers.
type Response struct {
	Status string                 `json:"status"`
	Checks map[string]CheckStatus `json:"checks,omitempty"`
}

// Registry tracks startup, liveness, readiness, and drain state alongside
// registered dependency checks.
type Registry struct {
	started  atomic.Bool
	draining atomic.Bool

	mu     sync.RWMutex
	checks []registeredCheck
	logger *slog.Logger
}

// New creates a health Registry. Startup defaults to false until SetStarted(true)
// is called (so /startupz and /readyz return 503 until initialization completes).
func New(logger *slog.Logger) *Registry {
	if logger == nil {
		logger = slog.Default()
	}
	return &Registry{
		logger: logger,
	}
}

// Register adds a named dependency check. If required is true, failure causes
// /readyz to return HTTP 503. Non-positive timeout defaults to 2s.
// Register panics if another check already uses name.
func (r *Registry) Register(name string, required bool, timeout time.Duration, fn CheckFunc) {
	if name == "" || fn == nil {
		return
	}
	if timeout <= 0 {
		timeout = defaultCheckTimeout
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, check := range r.checks {
		if check.name == name {
			panic("health: duplicate check name: " + name)
		}
	}
	r.checks = append(r.checks, registeredCheck{
		name:     name,
		required: required,
		fn:       fn,
		timeout:  timeout,
	})
}

// SetStarted marks whether mandatory application initialization has completed.
func (r *Registry) SetStarted(ready bool) {
	r.started.Store(ready)
}

// MarkDraining transitions readiness to false during graceful shutdown so load
// balancers stop sending new traffic before the listener closes.
func (r *Registry) MarkDraining() {
	r.draining.Store(true)
}

// IsReady reports whether the registry is started and not draining.
func (r *Registry) IsReady() bool {
	return r.started.Load() && !r.draining.Load()
}

// LiveHandler serves GET /livez. Liveness intentionally avoids checking
// transient external dependencies (such as databases) to prevent restart storms.
func (r *Registry) LiveHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		writeJSON(w, r.logger, req.Context(), http.StatusOK, Response{Status: "ok"})
	}
}

// StartupHandler serves GET /startupz, returning 200 once SetStarted(true) has
// been called and 503 beforehand.
func (r *Registry) StartupHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if !r.started.Load() {
			writeJSON(w, r.logger, req.Context(), http.StatusServiceUnavailable, Response{Status: "starting"})
			return
		}
		writeJSON(w, r.logger, req.Context(), http.StatusOK, Response{Status: "ok"})
	}
}

// ReadyHandler serves GET /readyz. Returns 503 when not started, when draining,
// or when any required check fails or exceeds its deadline (even if a callback
// ignored ctx and returned nil, H-02). Raw callback error strings are never
// included in HTTP responses or default failure logs to prevent leaking secrets (H-03).
func (r *Registry) ReadyHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		writeUnavailable := func() bool {
			status := "starting"
			if r.started.Load() {
				if !r.draining.Load() {
					return false
				}
				status = "draining"
			}
			writeJSON(w, r.logger, req.Context(), http.StatusServiceUnavailable, Response{Status: status})
			return true
		}
		if writeUnavailable() {
			return
		}

		r.mu.RLock()
		snapshot := slices.Clone(r.checks)
		r.mu.RUnlock()

		if len(snapshot) == 0 {
			writeJSON(w, r.logger, req.Context(), http.StatusOK, Response{Status: "ok"})
			return
		}

		results := make(map[string]CheckStatus, len(snapshot))
		allOK := true
		for _, chk := range snapshot {
			var (
				err error
				dur time.Duration
			)
			// Short-circuit remaining checks if the probe request itself expired.
			if reqErr := req.Context().Err(); reqErr != nil {
				err = reqErr
			} else {
				checkCtx, cancel := context.WithTimeout(req.Context(), chk.timeout)
				start := time.Now()
				err = runCheckSafely(checkCtx, chk.fn)
				dur = time.Since(start)
				// Classify elapsed timeout/cancellation BEFORE calling cancel() so a
				// check that ignored ctx and returned nil is still marked unhealthy (H-02).
				if err == nil && checkCtx.Err() != nil {
					err = checkCtx.Err()
				}
				cancel()
			}

			status := "ok"
			if err != nil {
				status = "unhealthy"
				if chk.required {
					allOK = false
				}
				r.logger.WarnContext(req.Context(), "health check failed",
					slog.String("check", chk.name),
					slog.Bool("required", chk.required),
					slog.String("reason", classifyCheckError(err)),
					slog.Float64("duration_ms", float64(dur.Microseconds())/1000.0),
				)
			}
			results[chk.name] = CheckStatus{
				Status:     status,
				Required:   chk.required,
				DurationMs: float64(dur.Microseconds()) / 1000.0,
			}
		}

		// A dependency check may have overlapped a shutdown or startup reset.
		if writeUnavailable() {
			return
		}
		if !allOK {
			writeJSON(w, r.logger, req.Context(), http.StatusServiceUnavailable, Response{
				Status: "not_ready",
				Checks: results,
			})
			return
		}
		writeJSON(w, r.logger, req.Context(), http.StatusOK, Response{
			Status: "ok",
			Checks: results,
		})
	}
}

func classifyCheckError(err error) string {
	switch {
	case errors.Is(err, errPanicCheck):
		return "panic"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "check_failed"
	}
}

func runCheckSafely(ctx context.Context, fn CheckFunc) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = errPanicCheck
			if s, ok := rec.(string); ok && strings.TrimSpace(s) != "" {
				err = errPanicCheck
			}
		}
	}()
	return fn(ctx)
}

var errPanicCheck = errString("health check panicked")

type errString string

func (e errString) Error() string { return string(e) }

func writeJSON(w http.ResponseWriter, logger *slog.Logger, ctx context.Context, status int, payload Response) {
	body, err := json.Marshal(payload)
	if err != nil {
		logger.ErrorContext(ctx, "failed to encode health response", slog.Any("error", err))
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		logger.ErrorContext(ctx, "failed to write health response", slog.Any("error", err))
	}
}
