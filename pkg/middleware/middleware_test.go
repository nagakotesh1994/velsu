package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nagakotesh1994/velsu/pkg/response"
)

func TestChainOrder(t *testing.T) {
	var order []string
	makeMW := func(name string) Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				order = append(order, name+":before")
				next.ServeHTTP(w, r)
				order = append(order, name+":after")
			})
		}
	}

	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		order = append(order, "handler")
		w.WriteHeader(http.StatusOK)
	}), makeMW("first"), nil, makeMW("second"))

	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	want := []string{"first:before", "second:before", "handler", "second:after", "first:after"}
	if !slices.Equal(order, want) {
		t.Fatalf("got order %v, want %v", order, want)
	}
}

func TestRequestID(t *testing.T) {
	tests := []struct {
		name      string
		incoming  string
		wantExact string
	}{
		{
			name:     "generates hex ID when header missing",
			incoming: "",
		},
		{
			name:      "reuses valid incoming ID",
			incoming:  "req-abc-123",
			wantExact: "req-abc-123",
		},
		{
			name:     "rejects ID with spaces",
			incoming: "bad id with spaces",
		},
		{
			name:     "rejects oversized ID",
			incoming: strings.Repeat("a", maxRequestIDLen+1),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var ctxID string
			h := RequestID()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				ctxID = RequestIDFromContext(r.Context())
				w.WriteHeader(http.StatusOK)
			}))

			req := httptest.NewRequest(http.MethodGet, "/test", nil)
			if tc.incoming != "" {
				req.Header.Set(HeaderRequestID, tc.incoming)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			hdrID := rec.Header().Get(HeaderRequestID)
			if hdrID == "" {
				t.Fatal("expected non-empty X-Request-ID header")
			}
			if ctxID != hdrID {
				t.Fatalf("context ID %q != header ID %q", ctxID, hdrID)
			}
			if tc.wantExact != "" && hdrID != tc.wantExact {
				t.Fatalf("got ID %q, want %q", hdrID, tc.wantExact)
			}
			if tc.wantExact == "" && tc.incoming != "" && hdrID == tc.incoming {
				t.Fatalf("expected invalid incoming ID %q to be replaced", tc.incoming)
			}
			if tc.wantExact == "" && tc.incoming == "" && len(hdrID) != 32 {
				t.Fatalf("expected 32-char hex ID, got %q (len=%d)", hdrID, len(hdrID))
			}
		})
	}
}

func TestLogger(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      string
		wantLevel string
	}{
		{name: "200 logs INFO", status: http.StatusOK, body: "hello", wantLevel: "INFO"},
		{name: "404 logs WARN", status: http.StatusNotFound, body: "missing", wantLevel: "WARN"},
		{name: "500 logs ERROR", status: http.StatusInternalServerError, body: "fail", wantLevel: "ERROR"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&buf, nil))

			h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				// Calling WriteHeader twice must not overwrite recorded status.
				w.WriteHeader(http.StatusTeapot)
				_, _ = w.Write([]byte(tc.body))
			}), RequestID(), Logger(logger))

			req := httptest.NewRequest(http.MethodGet, "/items", nil)
			req.Header.Set(HeaderRequestID, "req-log-1")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			var entry map[string]any
			if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
				t.Fatalf("invalid JSON log %q: %v", buf.String(), err)
			}
			if entry["level"] != tc.wantLevel {
				t.Fatalf("got level %v, want %v", entry["level"], tc.wantLevel)
			}
			if entry["method"] != http.MethodGet {
				t.Fatalf("got method %v, want GET", entry["method"])
			}
			if entry["path"] != "/items" {
				t.Fatalf("got path %v, want /items", entry["path"])
			}
			if int(entry["status"].(float64)) != tc.status {
				t.Fatalf("got status %v, want %d", entry["status"], tc.status)
			}
			if int(entry["bytes"].(float64)) != len(tc.body) {
				t.Fatalf("got bytes %v, want %d", entry["bytes"], len(tc.body))
			}
			if entry["request_id"] != "req-log-1" {
				t.Fatalf("got request_id %v, want req-log-1", entry["request_id"])
			}
		})
	}
}

func TestStatusWriterUnwrap(t *testing.T) {
	rec := httptest.NewRecorder()
	sw := newStatusWriter(rec)
	if sw.Unwrap() != rec {
		t.Fatal("expected Unwrap to return underlying ResponseWriter")
	}
}

type informationalRecorder struct {
	header  http.Header
	codes   []int
	written []byte
}

func (r *informationalRecorder) Header() http.Header { return r.header }
func (r *informationalRecorder) WriteHeader(code int) {
	r.codes = append(r.codes, code)
}
func (r *informationalRecorder) Write(p []byte) (int, error) {
	r.written = append(r.written, p...)
	return len(p), nil
}

func TestStatusWriterInformational1xx(t *testing.T) {
	rec := &informationalRecorder{header: make(http.Header)}
	sw := newStatusWriter(rec)

	sw.WriteHeader(http.StatusContinue)
	sw.WriteHeader(http.StatusEarlyHints)
	if sw.wroteHeader {
		t.Fatal("interim 1xx responses must not latch wroteHeader")
	}

	sw.WriteHeader(http.StatusCreated)
	sw.WriteHeader(http.StatusTeapot) // ignored after final status
	if !sw.wroteHeader || sw.status != http.StatusCreated {
		t.Fatalf("got wroteHeader=%v status=%d, want true/201", sw.wroteHeader, sw.status)
	}
	wantCodes := []int{http.StatusContinue, http.StatusEarlyHints, http.StatusCreated}
	if !slices.Equal(rec.codes, wantCodes) {
		t.Fatalf("got codes %v, want %v", rec.codes, wantCodes)
	}

	// 101 Switching Protocols IS a final status.
	rec101 := &informationalRecorder{header: make(http.Header)}
	sw101 := newStatusWriter(rec101)
	sw101.WriteHeader(http.StatusSwitchingProtocols)
	if !sw101.wroteHeader || sw101.status != http.StatusSwitchingProtocols {
		t.Fatalf("expected 101 to latch final status, got wroteHeader=%v status=%d", sw101.wroteHeader, sw101.status)
	}
}

func TestRecover(t *testing.T) {
	t.Run("catches panic and writes RFC 7807 500", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))

		h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			panic("unexpected boom")
		}), RequestID(), Recover(logger))

		req := httptest.NewRequest(http.MethodPost, "/explode", nil)
		req.Header.Set(HeaderRequestID, "req-panic-1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("got status %d, want 500", rec.Code)
		}
		var prob response.Problem
		if err := json.NewDecoder(rec.Body).Decode(&prob); err != nil {
			t.Fatalf("decode problem: %v", err)
		}
		if prob.Code != "INTERNAL_ERROR" {
			t.Fatalf("got code %q, want INTERNAL_ERROR", prob.Code)
		}
		if strings.Contains(rec.Body.String(), "unexpected boom") {
			t.Fatal("panic details must not leak to HTTP client")
		}
		if !strings.Contains(buf.String(), "unexpected boom") || !strings.Contains(buf.String(), "req-panic-1") {
			t.Fatalf("expected panic log to include value and request_id, got %s", buf.String())
		}
	})

	t.Run("does not overwrite already-sent headers", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))

		h := Recover(logger)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte("partial"))
			panic("late panic")
		}))

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/partial", nil))

		if rec.Code != http.StatusAccepted {
			t.Fatalf("got status %d, want 202", rec.Code)
		}
		if rec.Body.String() != "partial" {
			t.Fatalf("got body %q, want %q", rec.Body.String(), "partial")
		}
	})

	t.Run("re-panics http.ErrAbortHandler", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, nil))

		h := Recover(logger)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			panic(http.ErrAbortHandler)
		}))

		defer func() {
			got := recover()
			if got != http.ErrAbortHandler {
				t.Fatalf("got panic %v, want http.ErrAbortHandler", got)
			}
		}()

		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/abort", nil))
	})
}

func TestCORS(t *testing.T) {
	tests := []struct {
		name        string
		cfg         CORSConfig
		method      string
		origin      string
		reqMethod   string
		wantStatus  int
		wantOrigin  string
		wantCreds   string
		wantMaxAge  string
		wantExpose  string
		wantHandled bool
	}{
		{
			name:        "no origin header passes straight through",
			cfg:         CORSConfig{AllowedOrigins: []string{"https://app.example.com"}},
			method:      http.MethodGet,
			wantStatus:  http.StatusOK,
			wantHandled: true,
		},
		{
			name:        "exact allowed origin sets header",
			cfg:         CORSConfig{AllowedOrigins: []string{"https://app.example.com"}, AllowCredentials: true, ExposedHeaders: []string{"X-Request-ID"}},
			method:      http.MethodGet,
			origin:      "https://app.example.com",
			wantStatus:  http.StatusOK,
			wantOrigin:  "https://app.example.com",
			wantCreds:   "true",
			wantExpose:  "X-Request-ID",
			wantHandled: true,
		},
		{
			name:        "wildcard without credentials sends star",
			cfg:         CORSConfig{AllowedOrigins: []string{"*"}},
			method:      http.MethodGet,
			origin:      "https://anywhere.example.com",
			wantStatus:  http.StatusOK,
			wantOrigin:  "*",
			wantHandled: true,
		},
		{
			name:        "wildcard with credentials does not echo star",
			cfg:         CORSConfig{AllowedOrigins: []string{"*"}, AllowCredentials: true},
			method:      http.MethodGet,
			origin:      "https://anywhere.example.com",
			wantStatus:  http.StatusOK,
			wantOrigin:  "",
			wantHandled: true,
		},
		{
			name:       "preflight allowed origin returns 204",
			cfg:        CORSConfig{AllowedOrigins: []string{"https://app.example.com"}, MaxAge: 600},
			method:     http.MethodOptions,
			origin:     "https://app.example.com",
			reqMethod:  http.MethodPost,
			wantStatus: http.StatusNoContent,
			wantOrigin: "https://app.example.com",
			wantMaxAge: "600",
		},
		{
			name:       "preflight disallowed origin returns 403",
			cfg:        CORSConfig{AllowedOrigins: []string{"https://app.example.com"}},
			method:     http.MethodOptions,
			origin:     "https://evil.example.com",
			reqMethod:  http.MethodPost,
			wantStatus: http.StatusForbidden,
			wantOrigin: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			h := CORS(tc.cfg)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				w.WriteHeader(http.StatusOK)
			}))

			req := httptest.NewRequest(tc.method, "/api/v1/items", nil)
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.reqMethod != "" {
				req.Header.Set("Access-Control-Request-Method", tc.reqMethod)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("got status %d, want %d", rec.Code, tc.wantStatus)
			}
			if called != tc.wantHandled {
				t.Fatalf("handler called=%v, want %v", called, tc.wantHandled)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != tc.wantOrigin {
				t.Fatalf("got Allow-Origin %q, want %q", got, tc.wantOrigin)
			}
			if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != tc.wantCreds {
				t.Fatalf("got Allow-Credentials %q, want %q", got, tc.wantCreds)
			}
			if got := rec.Header().Get("Access-Control-Max-Age"); got != tc.wantMaxAge {
				t.Fatalf("got Max-Age %q, want %q", got, tc.wantMaxAge)
			}
			if got := rec.Header().Get("Access-Control-Expose-Headers"); got != tc.wantExpose {
				t.Fatalf("got Expose-Headers %q, want %q", got, tc.wantExpose)
			}
			if tc.origin != "" && !slices.Contains(rec.Header().Values("Vary"), "Origin") {
				t.Fatal("expected Vary: Origin header")
			}
		})
	}
}
