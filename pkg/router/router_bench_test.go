package router

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nagakotesh1994/velsu/pkg/middleware"
	"github.com/nagakotesh1994/velsu/pkg/response"
)

type benchItemReq struct {
	Name     string `json:"name" validate:"required,min=2,max=50"`
	Category string `json:"category,omitempty" validate:"omitempty,oneof=tool weapon relic"`
}

type benchItemRes struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func BenchmarkStdMuxStatic(b *testing.B) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
	}
}

func BenchmarkVelsuStatic(b *testing.B) {
	r := New()
	r.Get("/healthz", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
	}
}

func BenchmarkStdMuxPathParam(b *testing.B) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/items/{id}", func(w http.ResponseWriter, r *http.Request) {
		_ = response.JSON(w, http.StatusOK, benchItemRes{ID: r.PathValue("id"), Name: "vel"})
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/items/item-42", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
	}
}

func BenchmarkVelsuPathParam(b *testing.B) {
	r := New()
	api := r.Group("/api/v1")
	api.Get("/items/{id}", func(w http.ResponseWriter, req *http.Request) {
		_ = response.JSON(w, http.StatusOK, benchItemRes{ID: req.PathValue("id"), Name: "vel"})
	})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/items/item-42", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
	}
}

func BenchmarkStdMuxJSONPost(b *testing.B) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/items", func(w http.ResponseWriter, r *http.Request) {
		var in benchItemReq
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		_ = response.JSON(w, http.StatusCreated, benchItemRes{ID: "1", Name: in.Name})
	})
	payload := []byte(`{"name":"Shakti Vel","category":"relic"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/items", bytes.NewReader(payload))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			b.Fatalf("got status %d", rec.Code)
		}
	}
}

func BenchmarkVelsuTypedJSONPost(b *testing.B) {
	r := New()
	api := r.Group("/api/v1")
	HandleTyped(api, "POST /items", func(ctx context.Context, req benchItemReq) (benchItemRes, error) {
		return benchItemRes{ID: "1", Name: req.Name}, nil
	}, WithStatus(http.StatusCreated))
	payload := []byte(`{"name":"Shakti Vel","category":"relic"}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/items", bytes.NewReader(payload))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			b.Fatalf("got status %d", rec.Code)
		}
	}
}

func BenchmarkVelsuWithMiddlewareStack(b *testing.B) {
	r := New()
	r.Use(
		middleware.RequestID(),
		middleware.Recover(nil),
		middleware.CORS(middleware.CORSConfig{AllowedOrigins: []string{"*"}}),
	)
	r.Get("/healthz", func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	})
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
	}
}
