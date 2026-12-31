package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nagakotesh1994/velsu/pkg/middleware"
	"github.com/nagakotesh1994/velsu/pkg/response"
)

func TestJoinPattern(t *testing.T) {
	tests := []struct {
		name        string
		prefix      string
		pattern     string
		wantMethod  string
		wantPath    string
		wantPattern string
	}{
		{
			name:        "root route",
			prefix:      "",
			pattern:     "GET /healthz",
			wantMethod:  "GET",
			wantPath:    "/healthz",
			wantPattern: "GET /healthz",
		},
		{
			name:        "group prefix joined",
			prefix:      "/api/v1",
			pattern:     "post /items",
			wantMethod:  "POST",
			wantPath:    "/api/v1/items",
			wantPattern: "POST /api/v1/items",
		},
		{
			name:        "trailing slash on prefix trimmed",
			prefix:      "/api/v1/",
			pattern:     "GET /items/{id}",
			wantMethod:  "GET",
			wantPath:    "/api/v1/items/{id}",
			wantPattern: "GET /api/v1/items/{id}",
		},
		{
			name:        "exact match anchor preserved",
			prefix:      "/api/v1",
			pattern:     "GET /{$}",
			wantMethod:  "GET",
			wantPath:    "/api/v1/{$}",
			wantPattern: "GET /api/v1/{$}",
		},
		{
			name:        "pattern without method",
			prefix:      "/api",
			pattern:     "/status",
			wantMethod:  "",
			wantPath:    "/api/status",
			wantPattern: "/api/status",
		},
		{
			name:        "host pattern preserved at root",
			prefix:      "",
			pattern:     "GET example.com/ping",
			wantMethod:  "GET",
			wantPath:    "example.com/ping",
			wantPattern: "GET example.com/ping",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, p, full := joinPattern(tc.prefix, tc.pattern)
			if m != tc.wantMethod || p != tc.wantPath || full != tc.wantPattern {
				t.Fatalf("got (%q, %q, %q), want (%q, %q, %q)", m, p, full, tc.wantMethod, tc.wantPath, tc.wantPattern)
			}
		})
	}
}

func TestRouterGroupsMiddlewareAndParams(t *testing.T) {
	var trace []string
	var mu sync.Mutex
	record := func(step string) {
		mu.Lock()
		trace = append(trace, step)
		mu.Unlock()
	}
	mw := func(name string) middleware.Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				record(name)
				next.ServeHTTP(w, r)
			})
		}
	}

	r := New()
	r.Use(mw("root"))

	api := r.Group("/api/v1", mw("api"))
	items := api.Group("/items", mw("items"))
	items.Get("/{id}", func(w http.ResponseWriter, req *http.Request) {
		record("handler:" + req.PathValue("id"))
		w.WriteHeader(http.StatusOK)
	})

	// Sibling group must not inherit items middleware.
	other := api.Group("/other")
	other.Get("/ping", func(w http.ResponseWriter, req *http.Request) {
		record("ping")
		w.WriteHeader(http.StatusOK)
	})

	// Adding middleware to items later must not mutate already-registered /{id}.
	items.Use(mw("late"))

	t.Run("nested group order and path param", func(t *testing.T) {
		trace = nil
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/items/abc-99", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("got status %d, want 200", rec.Code)
		}
		want := []string{"root", "api", "items", "handler:abc-99"}
		if !slices.Equal(trace, want) {
			t.Fatalf("got trace %v, want %v", trace, want)
		}
	})

	t.Run("sibling group isolated", func(t *testing.T) {
		trace = nil
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/other/ping", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("got status %d, want 200", rec.Code)
		}
		want := []string{"root", "api", "ping"}
		if !slices.Equal(trace, want) {
			t.Fatalf("got trace %v, want %v", trace, want)
		}
	})

	t.Run("root middleware runs on 404", func(t *testing.T) {
		trace = nil
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/does-not-exist", nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("got status %d, want 404", rec.Code)
		}
		if !slices.Equal(trace, []string{"root"}) {
			t.Fatalf("got trace %v, want [root]", trace)
		}
	})

	t.Run("method mismatch returns 405", func(t *testing.T) {
		trace = nil
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/other/ping", nil))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("got status %d, want 405", rec.Code)
		}
		if !slices.Equal(trace, []string{"root"}) {
			t.Fatalf("got trace %v, want [root]", trace)
		}
	})

	t.Run("Routes returns defensive copy", func(t *testing.T) {
		routes := r.Routes()
		if len(routes) != 2 {
			t.Fatalf("got %d routes, want 2", len(routes))
		}
		routes[0].Path = "/mutated"
		if r.Routes()[0].Path == "/mutated" {
			t.Fatal("Routes() must return a defensive copy")
		}
	})
}

func TestHandleTyped(t *testing.T) {
	type createReq struct {
		Name string `json:"name"`
	}
	type createRes struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		RequestID string `json:"request_id,omitempty"`
	}

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	r := New(WithLogger(logger), WithMaxBodyBytes(64))
	r.Use(middleware.RequestID())

	HandleTyped(r, "POST /items", func(ctx context.Context, req createReq) (createRes, error) {
		if req.Name == "" {
			return createRes{}, response.NewProblemError(http.StatusUnprocessableEntity, "VALIDATION_ERROR", "name is required")
		}
		if req.Name == "secret-fail" {
			return createRes{}, errors.New("internal db credential leak")
		}
		return createRes{
			ID:        "123",
			Name:      req.Name,
			RequestID: middleware.RequestIDFromContext(ctx),
		}, nil
	}, WithStatus(http.StatusCreated), WithDisallowUnknownFields())

	HandleTyped(r, "DELETE /items/{id}", func(ctx context.Context, _ Empty) (Empty, error) {
		return Empty{}, nil
	})

	HandleTyped(r, "GET /ping", func(ctx context.Context, _ Empty) (map[string]string, error) {
		return map[string]string{"status": "ok"}, nil
	})

	tests := []struct {
		name       string
		method     string
		target     string
		body       string
		wantStatus int
		check      func(t *testing.T, rec *httptest.ResponseRecorder)
	}{
		{
			name:       "valid POST returns 201 and propagates context",
			method:     http.MethodPost,
			target:     "/items",
			body:       `{"name":"spear"}`,
			wantStatus: http.StatusCreated,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				var got createRes
				if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
					t.Fatalf("decode: %v", err)
				}
				if got.ID != "123" || got.Name != "spear" || got.RequestID == "" {
					t.Fatalf("unexpected response %+v", got)
				}
			},
		},
		{
			name:       "empty body for non-empty Req returns 400",
			method:     http.MethodPost,
			target:     "/items",
			body:       "",
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "malformed JSON returns 400",
			method:     http.MethodPost,
			target:     "/items",
			body:       `{"name":`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "unknown field rejected when enabled",
			method:     http.MethodPost,
			target:     "/items",
			body:       `{"name":"x","extra":1}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "trailing JSON value rejected",
			method:     http.MethodPost,
			target:     "/items",
			body:       `{"name":"x"}{"name":"y"}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "oversized body returns 413",
			method:     http.MethodPost,
			target:     "/items",
			body:       `{"name":"` + strings.Repeat("a", 80) + `"}`,
			wantStatus: http.StatusRequestEntityTooLarge,
		},
		{
			name:       "ProblemError status and code preserved",
			method:     http.MethodPost,
			target:     "/items",
			body:       `{"name":""}`,
			wantStatus: http.StatusUnprocessableEntity,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				var p response.Problem
				if err := json.NewDecoder(rec.Body).Decode(&p); err != nil {
					t.Fatalf("decode: %v", err)
				}
				if p.Code != "VALIDATION_ERROR" {
					t.Fatalf("got code %q, want VALIDATION_ERROR", p.Code)
				}
			},
		},
		{
			name:       "unexpected error sanitized to 500",
			method:     http.MethodPost,
			target:     "/items",
			body:       `{"name":"secret-fail"}`,
			wantStatus: http.StatusInternalServerError,
			check: func(t *testing.T, rec *httptest.ResponseRecorder) {
				if strings.Contains(rec.Body.String(), "credential") {
					t.Fatal("internal error must not leak to client")
				}
			},
		},
		{
			name:       "Empty request and response returns 204",
			method:     http.MethodDelete,
			target:     "/items/123",
			wantStatus: http.StatusNoContent,
		},
		{
			name:       "Empty request with JSON response returns 200",
			method:     http.MethodGet,
			target:     "/ping",
			wantStatus: http.StatusOK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var body io.Reader
			if tc.body != "" {
				body = strings.NewReader(tc.body)
			}
			req := httptest.NewRequest(tc.method, tc.target, body)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("got status %d (body=%s), want %d", rec.Code, rec.Body.String(), tc.wantStatus)
			}
			if tc.check != nil {
				tc.check(t, rec)
			}
		})
	}
}

func TestRouterConcurrentRequests(t *testing.T) {
	r := New()
	r.Use(middleware.RequestID())
	r.Get("/health", func(w http.ResponseWriter, req *http.Request) {
		_ = response.JSON(w, http.StatusOK, map[string]string{"ok": "true"})
	})

	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
			if rec.Code != http.StatusOK {
				t.Errorf("got status %d, want 200", rec.Code)
			}
		}()
	}
	wg.Wait()
}

func TestHandleTypedValidationAndMetadata(t *testing.T) {
	type validatedReq struct {
		Name  string `json:"name" validate:"required,min=2"`
		Email string `json:"email" validate:"omitempty,email"`
	}
	type validatedRes struct {
		ID string `json:"id"`
	}

	r := New()
	HandleTyped(r, "POST /users", func(ctx context.Context, req validatedReq) (validatedRes, error) {
		return validatedRes{ID: "u-1"}, nil
	},
		WithStatus(http.StatusCreated),
		WithSummary("Create user"),
		WithDescription("Validates and creates a new user."),
		WithTags("users"),
		WithOperationID("createUser"),
	)

	HandleTyped(r, "POST /raw", func(ctx context.Context, req validatedReq) (validatedRes, error) {
		return validatedRes{ID: "raw-1"}, nil
	}, WithSkipValidation())

	t.Run("invalid body returns RFC 9457 422 with field errors", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(`{"name":"a","email":"bad"}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("got status %d (body=%s), want 422", rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); got != "application/problem+json; charset=utf-8" {
			t.Fatalf("got Content-Type %q, want problem+json", got)
		}
		var prob response.Problem
		if err := json.NewDecoder(rec.Body).Decode(&prob); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if prob.Code != "VALIDATION_ERROR" || len(prob.Errors) != 2 {
			t.Fatalf("unexpected problem: %+v", prob)
		}
	})

	t.Run("WithSkipValidation bypasses struct tags", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/raw", strings.NewReader(`{"name":""}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("got status %d, want 200", rec.Code)
		}
	})

	t.Run("route metadata recorded and defensively copied", func(t *testing.T) {
		routes := r.Routes()
		var found RouteInfo
		for _, rt := range routes {
			if rt.Path == "/users" {
				found = rt
				break
			}
		}
		if !found.IsTyped || found.Summary != "Create user" || found.Description != "Validates and creates a new user." || found.OperationID != "createUser" || found.SuccessStatus != http.StatusCreated {
			t.Fatalf("unexpected metadata: %+v", found)
		}
		if found.RequestType != reflect.TypeOf(validatedReq{}) || found.ResponseType != reflect.TypeOf(validatedRes{}) {
			t.Fatalf("unexpected reflect types: req=%v res=%v", found.RequestType, found.ResponseType)
		}
		if !slices.Equal(found.Tags, []string{"users"}) {
			t.Fatalf("unexpected tags: %v", found.Tags)
		}
		found.Tags[0] = "mutated"
		for _, rt := range r.Routes() {
			if rt.Path == "/users" && rt.Tags[0] == "mutated" {
				t.Fatal("Routes() must defensively copy Tags")
			}
		}
	})
}

func TestRouterPanicLeavesMutexUnlocked(t *testing.T) {
	r := New()
	r.Get("/dup", func(w http.ResponseWriter, req *http.Request) {})

	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic on duplicate route registration")
			}
		}()
		r.Get("/dup", func(w http.ResponseWriter, req *http.Request) {})
	}()

	// Must not deadlock after recovered panic.
	if got := len(r.Routes()); got != 1 {
		t.Fatalf("got %d routes, want 1", got)
	}
	r.Get("/after", func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/after", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d, want 200", rec.Code)
	}
}

func TestRouterFreezePreventsLateMutation(t *testing.T) {
	r := New()
	r.Get("/ok", func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/ok", nil))
	if !r.IsFrozen() {
		t.Fatal("expected router to be frozen after ServeHTTP")
	}

	defer func() {
		if recover() == nil {
			t.Fatal("expected panic when registering route after Freeze")
		}
	}()
	r.Get("/late", func(w http.ResponseWriter, req *http.Request) {})
}

func TestHandleTypedCollectionsNullAndEncodeError(t *testing.T) {
	type Item struct {
		Name string `json:"name" validate:"required,min=2"`
	}

	r := New()
	HandleTyped(r, "POST /ptr", func(ctx context.Context, req *Item) (Empty, error) {
		return Empty{}, nil
	})
	HandleTyped(r, "POST /slice", func(ctx context.Context, req []Item) (Empty, error) {
		return Empty{}, nil
	})
	HandleTyped(r, "POST /map", func(ctx context.Context, req map[string]Item) (Empty, error) {
		return Empty{}, nil
	})
	HandleTyped(r, "GET /bad-encode", func(ctx context.Context, _ Empty) (map[string]float64, error) {
		return map[string]float64{"x": math.NaN()}, nil
	})

	tests := []struct {
		name       string
		method     string
		path       string
		body       string
		wantStatus int
	}{
		{name: "null pointer body rejected", method: http.MethodPost, path: "/ptr", body: `null`, wantStatus: http.StatusBadRequest},
		{name: "invalid pointer body returns 422", method: http.MethodPost, path: "/ptr", body: `{"name":"x"}`, wantStatus: http.StatusUnprocessableEntity},
		{name: "invalid root slice returns 422", method: http.MethodPost, path: "/slice", body: `[{"name":"x"}]`, wantStatus: http.StatusUnprocessableEntity},
		{name: "null root slice rejected", method: http.MethodPost, path: "/slice", body: `null`, wantStatus: http.StatusBadRequest},
		{name: "invalid root map returns 422", method: http.MethodPost, path: "/map", body: `{"a":{"name":"x"}}`, wantStatus: http.StatusUnprocessableEntity},
		{name: "encode failure returns 500 problem", method: http.MethodGet, path: "/bad-encode", wantStatus: http.StatusInternalServerError},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var body io.Reader
			if tc.body != "" {
				body = strings.NewReader(tc.body)
			}
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, body))
			if rec.Code != tc.wantStatus {
				t.Fatalf("got status %d (body=%s), want %d", rec.Code, rec.Body.String(), tc.wantStatus)
			}
			if tc.wantStatus == http.StatusInternalServerError {
				if !strings.Contains(rec.Header().Get("Content-Type"), "application/problem+json") {
					t.Fatalf("expected RFC 9457 content type, got %q", rec.Header().Get("Content-Type"))
				}
			}
		})
	}
}

func TestHandleTypedRejectsIncompatibleTagsAndUnsafeMCP(t *testing.T) {
	t.Run("incompatible tag panics at registration", func(t *testing.T) {
		type badReq struct {
			Age int `json:"age" validate:"email"`
		}
		r := New()
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic for incompatible validation tag")
			}
		}()
		HandleTyped(r, "POST /bad", func(ctx context.Context, req badReq) (Empty, error) {
			return Empty{}, nil
		})
	})

	t.Run("MCP tool inside group with raw HTTP middleware panics", func(t *testing.T) {
		r := New()
		admin := r.Group("/admin", func(next http.Handler) http.Handler { return next })
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic when exposing MCP tool on group with raw HTTP middleware")
			}
		}()
		HandleTyped(admin, "POST /wipe", func(ctx context.Context, _ Empty) (Empty, error) {
			return Empty{}, nil
		}, WithMCPTool("wipe", "wipe"))
	})

	t.Run("duplicate MCP tool name panics at registration", func(t *testing.T) {
		r := New()
		HandleTyped(r, "POST /one", func(ctx context.Context, _ Empty) (Empty, error) {
			return Empty{}, nil
		}, WithMCPTool("dup_tool", "one"))
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic for duplicate MCP tool name")
			}
		}()
		HandleTyped(r, "POST /two", func(ctx context.Context, _ Empty) (Empty, error) {
			return Empty{}, nil
		}, WithMCPTool("dup_tool", "two"))
	})

	t.Run("MCP tool with root middleware requires Authorizer or WithAllowPublicMCP", func(t *testing.T) {
		r := New()
		r.Use(func(next http.Handler) http.Handler { return next })
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic when exposing MCP tool under root middleware without Authorizer or WithAllowPublicMCP")
			}
		}()
		HandleTyped(r, "POST /unguarded", func(ctx context.Context, _ Empty) (Empty, error) {
			return Empty{}, nil
		}, WithMCPTool("unguarded", "unguarded"))
	})

	t.Run("attaching root middleware after unguarded MCP tool panics", func(t *testing.T) {
		r := New()
		HandleTyped(r, "POST /unguarded", func(ctx context.Context, _ Empty) (Empty, error) {
			return Empty{}, nil
		}, WithMCPTool("unguarded", "unguarded"))
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic when adding root middleware after unguarded MCP tool")
			}
		}()
		r.Use(func(next http.Handler) http.Handler { return next })
	})
}

func TestRESTRejectsTopLevelNull(t *testing.T) {
	// SEC-03: top-level JSON literal null must be rejected for non-pointer
	// struct and scalar request types while valid zero values are accepted.
	type payload struct {
		Name string `json:"name"`
	}
	var structCalls, intCalls int
	r := New()
	HandleTyped(r, "POST /struct", func(ctx context.Context, req payload) (Empty, error) {
		structCalls++
		return Empty{}, nil
	})
	HandleTyped(r, "POST /int", func(ctx context.Context, req int) (int, error) {
		intCalls++
		return req, nil
	})

	for _, body := range []string{`null`, "  null\n"} {
		rec1 := httptest.NewRecorder()
		r.ServeHTTP(rec1, httptest.NewRequest(http.MethodPost, "/struct", strings.NewReader(body)))
		if rec1.Code != http.StatusBadRequest {
			t.Fatalf("struct body %q: got status %d, want 400", body, rec1.Code)
		}
		rec2 := httptest.NewRecorder()
		r.ServeHTTP(rec2, httptest.NewRequest(http.MethodPost, "/int", strings.NewReader(body)))
		if rec2.Code != http.StatusBadRequest {
			t.Fatalf("int body %q: got status %d, want 400", body, rec2.Code)
		}
	}
	if structCalls != 0 || intCalls != 0 {
		t.Fatalf("expected handlers never called on null, got struct=%d int=%d", structCalls, intCalls)
	}

	// Valid zero value must still succeed.
	zeroRec := httptest.NewRecorder()
	r.ServeHTTP(zeroRec, httptest.NewRequest(http.MethodPost, "/int", strings.NewReader(`0`)))
	if zeroRec.Code != http.StatusOK || intCalls != 1 {
		t.Fatalf("expected 0 to succeed, got status=%d calls=%d body=%s", zeroRec.Code, intCalls, zeroRec.Body.String())
	}
}

func TestFreezeSerializesRegistration(t *testing.T) {
	// SEC-06: Freeze acquires the mutation lock so concurrent registration either
	// completes before Freeze returns or panics cleanly afterwards.
	r := New()
	var wg sync.WaitGroup
	var panics int
	var mu sync.Mutex
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			defer func() {
				if recover() != nil {
					mu.Lock()
					panics++
					mu.Unlock()
				}
			}()
			r.Get("/r/"+string(rune('a'+idx)), func(w http.ResponseWriter, _ *http.Request) {})
		}(i)
	}
	r.Freeze()
	afterCount := len(r.Routes())
	wg.Wait()
	if !r.IsFrozen() {
		t.Fatal("expected router frozen")
	}
	if len(r.Routes()) != afterCount {
		t.Fatalf("route count mutated after Freeze returned: before=%d after=%d", afterCount, len(r.Routes()))
	}
}
