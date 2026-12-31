package velsu_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nagakotesh1994/velsu"
	"github.com/nagakotesh1994/velsu/pkg/middleware"
	"github.com/nagakotesh1994/velsu/pkg/response"
)

func TestAppEndToEnd(t *testing.T) {
	type createReq struct {
		Name string `json:"name"`
	}
	type createRes struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	app := velsu.New(
		velsu.WithLogger(logger),
		velsu.WithMaxBodyBytes(1024),
	)
	app.Use(
		middleware.RequestID(),
		middleware.Logger(logger),
		middleware.Recover(logger),
		middleware.CORS(middleware.CORSConfig{AllowedOrigins: []string{"https://example.com"}}),
	)

	app.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := response.JSON(w, http.StatusOK, map[string]string{"status": "ok", "framework": "velsu"}); err != nil {
			t.Errorf("write healthz: %v", err)
		}
	})

	api := app.Group("/api/v1")
	velsu.Handle(api, "POST /items", func(ctx context.Context, req createReq) (createRes, error) {
		return createRes{ID: "item-1", Name: req.Name}, nil
	}, velsu.WithStatus(http.StatusCreated))

	velsu.Handle(app, "GET /panic", func(ctx context.Context, _ velsu.Empty) (velsu.Empty, error) {
		panic("boom")
	})

	t.Run("healthz returns JSON and request ID", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		req.Header.Set("Origin", "https://example.com")
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("got status %d, want 200", rec.Code)
		}
		if rec.Header().Get(middleware.HeaderRequestID) == "" {
			t.Fatal("expected X-Request-ID header")
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://example.com" {
			t.Fatalf("got Allow-Origin %q, want https://example.com", got)
		}
	})

	t.Run("group typed handler returns 201", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/items", strings.NewReader(`{"name":"vel"}`))
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("got status %d (body=%s), want 201", rec.Code, rec.Body.String())
		}
		var res createRes
		if err := json.NewDecoder(rec.Body).Decode(&res); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if res.ID != "item-1" || res.Name != "vel" {
			t.Fatalf("unexpected res: %+v", res)
		}
	})

	t.Run("recover middleware handles panic in typed handler", func(t *testing.T) {
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/panic", nil))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("got status %d, want 500", rec.Code)
		}
	})

	t.Run("routes list includes all registered routes", func(t *testing.T) {
		routes := app.Routes()
		if len(routes) != 3 {
			t.Fatalf("got %d routes, want 3: %+v", len(routes), routes)
		}
	})
}

func TestAppGracefulShutdown(t *testing.T) {
	app := velsu.New(velsu.WithServerConfig(velsu.ServerConfig{
		ShutdownTimeout: 2 * time.Second,
	}))
	app.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		_ = response.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- app.Serve(ctx, ln)
	}()

	resp, err := http.Get("http://" + ln.Addr().String() + "/healthz")
	if err != nil {
		cancel()
		t.Fatalf("GET /healthz: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("got status %d, want 200", resp.StatusCode)
	}

	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned unexpected error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Serve did not shut down promptly after context cancellation")
	}
}

func TestWithWriteTimeoutZeroAndFreeze(t *testing.T) {
	app := velsu.New(velsu.WithWriteTimeout(0))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- app.Serve(ctx, ln)
	}()

	time.Sleep(25 * time.Millisecond)
	if !app.IsFrozen() {
		cancel()
		t.Fatal("expected App.Serve to freeze router")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Serve: %v", err)
	}
}
