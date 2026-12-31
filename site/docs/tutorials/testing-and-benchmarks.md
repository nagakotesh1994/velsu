---
id: testing-and-benchmarks
title: "06. Testing & Benchmarks"
---

## What You'll Build

Table-driven HTTP tests with `net/http/httptest` covering happy paths and failure paths, plus commands to run Velsu's built-in benchmarks against raw `net/http.ServeMux`.

## Prerequisites

- Velsu repo cloned locally (or your own Velsu project).

## Complete Working Test (`app_test.go`)

```go
package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nagakotesh1994/velsu"
	"github.com/nagakotesh1994/velsu/pkg/response"
)

type CreateReq struct {
	Name string `json:"name" validate:"required,min=2"`
}

type ItemRes struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func newTestApp() *velsu.App {
	app := velsu.New()
	velsu.Handle(app, "POST /items", func(ctx context.Context, req CreateReq) (ItemRes, error) {
		return ItemRes{ID: "1", Name: req.Name}, nil
	}, velsu.WithStatus(http.StatusCreated))
	return app
}

func TestCreateItem(t *testing.T) {
	app := newTestApp()

	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{name: "valid", body: `{"name":"Vel"}`, wantStatus: http.StatusCreated},
		{name: "empty body", body: "", wantStatus: http.StatusBadRequest, wantCode: "INVALID_JSON"},
		{name: "too short", body: `{"name":"x"}`, wantStatus: http.StatusUnprocessableEntity, wantCode: "VALIDATION_ERROR"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/items", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			app.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("got status %d (body=%s), want %d", rec.Code, rec.Body.String(), tc.wantStatus)
			}
			if tc.wantCode != "" {
				var prob response.Problem
				if err := json.NewDecoder(rec.Body).Decode(&prob); err != nil {
					t.Fatalf("decode problem: %v", err)
				}
				if prob.Code != tc.wantCode {
					t.Fatalf("got code %q, want %q", prob.Code, tc.wantCode)
				}
			}
		})
	}
}
```

## Run Tests & Benchmarks in Velsu

```bash
go vet ./...
go test -race -cover ./...   # use `go test -cover ./...` on Windows without GCC
go build ./...

# Run Velsu vs raw net/http.ServeMux benchmarks
go test -bench=. -benchmem -benchtime=250ms -run=^$ ./pkg/router
```

## Expected Benchmark Behavior

- Initial baseline (Windows/amd64, Go `1.27.1`, AMD Ryzen 5 5600H, recorded before Phase 1 hardening):
  - `BenchmarkStdMuxStatic`: `679.0 ns/op`, `1024 B/op`, `10 allocs/op`
  - `BenchmarkVelsuStatic`: `712.2 ns/op`, `1024 B/op`, `10 allocs/op`
  - `BenchmarkStdMuxPathParam`: `1510 ns/op`, `1200 B/op`, `14 allocs/op`
  - `BenchmarkVelsuPathParam`: `1526 ns/op`, `1200 B/op`, `14 allocs/op`
- Always re-run benchmarks on your own target Linux hardware before drawing production conclusions.

## Common Mistakes / Troubleshooting

- **Calling `app.Get(...)` inside a subtest after `app.ServeHTTP(...)`:** Remember that `ServeHTTP` freezes the router—build a fresh `newTestApp()` per independent route configuration.
- **No `-race` on Windows without GCC:** GitHub Actions CI runs `go test -race -cover ./...` on Ubuntu on every push.
