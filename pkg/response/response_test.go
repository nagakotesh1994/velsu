package response

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestJSON(t *testing.T) {
	tests := []struct {
		name           string
		status         int
		data           any
		wantErr        bool
		wantContentTyp string
		wantBody       string
	}{
		{
			name:           "struct payload",
			status:         http.StatusOK,
			data:           map[string]string{"status": "ok"},
			wantContentTyp: "application/json; charset=utf-8",
			wantBody:       "{\"status\":\"ok\"}\n",
		},
		{
			name:           "created status",
			status:         http.StatusCreated,
			data:           struct{ ID string `json:"id"` }{ID: "42"},
			wantContentTyp: "application/json; charset=utf-8",
			wantBody:       "{\"id\":\"42\"}\n",
		},
		{
			name:           "no content omits body",
			status:         http.StatusNoContent,
			data:           map[string]string{"ignored": "yes"},
			wantContentTyp: "",
			wantBody:       "",
		},
		{
			name:    "unmarshalable payload returns error without writing headers",
			status:  http.StatusOK,
			data:    func() {},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			err := JSON(rec, tc.status, tc.data)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				if rec.Header().Get("Content-Type") != "" {
					t.Fatalf("expected no Content-Type on encode error, got %q", rec.Header().Get("Content-Type"))
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if rec.Code != tc.status {
				t.Fatalf("got status %d, want %d", rec.Code, tc.status)
			}
			if got := rec.Header().Get("Content-Type"); got != tc.wantContentTyp {
				t.Fatalf("got Content-Type %q, want %q", got, tc.wantContentTyp)
			}
			if got := rec.Body.String(); got != tc.wantBody {
				t.Fatalf("got body %q, want %q", got, tc.wantBody)
			}
		})
	}
}

func TestErrorAndWriteProblem(t *testing.T) {
	tests := []struct {
		name      string
		run       func(w http.ResponseWriter) error
		wantCode  int
		wantProb  Problem
	}{
		{
			name: "Error helper sets title from status",
			run: func(w http.ResponseWriter) error {
				return Error(w, http.StatusNotFound, "ITEM_NOT_FOUND", "item 7 not found")
			},
			wantCode: http.StatusNotFound,
			wantProb: Problem{
				Title:  "Not Found",
				Status: http.StatusNotFound,
				Code:   "ITEM_NOT_FOUND",
				Detail: "item 7 not found",
			},
		},
		{
			name: "WriteProblem defaults status to 500",
			run: func(w http.ResponseWriter) error {
				return WriteProblem(w, Problem{Code: "BOOM"})
			},
			wantCode: http.StatusInternalServerError,
			wantProb: Problem{
				Title:  "Internal Server Error",
				Status: http.StatusInternalServerError,
				Code:   "BOOM",
			},
		},
		{
			name: "unknown status uses fallback title",
			run: func(w http.ResponseWriter) error {
				return Error(w, 599, "CUSTOM", "custom error")
			},
			wantCode: 599,
			wantProb: Problem{
				Title:  "Error",
				Status: 599,
				Code:   "CUSTOM",
				Detail: "custom error",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			if err := tc.run(rec); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if rec.Code != tc.wantCode {
				t.Fatalf("got status %d, want %d", rec.Code, tc.wantCode)
			}
			if got := rec.Header().Get("Content-Type"); got != "application/problem+json; charset=utf-8" {
				t.Fatalf("got Content-Type %q, want problem+json", got)
			}
			var got Problem
			if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
				t.Fatalf("decode problem: %v", err)
			}
			if !reflect.DeepEqual(got, tc.wantProb) {
				t.Fatalf("got problem %+v, want %+v", got, tc.wantProb)
			}
		})
	}
}

func TestFromError(t *testing.T) {
	cause := errors.New("secret db password failed")

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
		wantDetail string
	}{
		{
			name:       "ProblemError preserves public fields",
			err:        NewProblemError(http.StatusBadRequest, "BAD_INPUT", "name is required"),
			wantStatus: http.StatusBadRequest,
			wantCode:   "BAD_INPUT",
			wantDetail: "name is required",
		},
		{
			name:       "wrapped ProblemError hides internal cause",
			err:        WrapProblemError(http.StatusServiceUnavailable, "DB_UNAVAILABLE", "database unavailable", cause),
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "DB_UNAVAILABLE",
			wantDetail: "database unavailable",
		},
		{
			name:       "generic error sanitized to 500",
			err:        cause,
			wantStatus: http.StatusInternalServerError,
			wantCode:   "INTERNAL_ERROR",
			wantDetail: "an internal error occurred",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			if err := FromError(rec, tc.err); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if rec.Code != tc.wantStatus {
				t.Fatalf("got status %d, want %d", rec.Code, tc.wantStatus)
			}
			var got Problem
			if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
				t.Fatalf("decode problem: %v", err)
			}
			if got.Code != tc.wantCode || got.Detail != tc.wantDetail {
				t.Fatalf("got problem %+v, want code=%q detail=%q", got, tc.wantCode, tc.wantDetail)
			}
		})
	}

	wrapped := WrapProblemError(http.StatusBadGateway, "UPSTREAM", "upstream error", cause)
	if !errors.Is(wrapped, cause) {
		t.Fatal("expected WrapProblemError to unwrap to original cause")
	}
	if wrapped.Error() != cause.Error() {
		t.Fatalf("expected Error() to return cause message, got %q", wrapped.Error())
	}
}

func TestNewValidationError(t *testing.T) {
	fieldErrs := []FieldError{
		{Field: "name", Rule: "required", Message: "name is required"},
		{Field: "email", Rule: "email", Message: "email must be a valid email address"},
	}
	pe := NewValidationError(fieldErrs)
	// Mutate caller slice to verify defensive copy.
	fieldErrs[0].Field = "mutated"

	rec := httptest.NewRecorder()
	if err := FromError(rec, pe); err != nil {
		t.Fatalf("FromError: %v", err)
	}
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("got status %d, want 422", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/problem+json; charset=utf-8" {
		t.Fatalf("got Content-Type %q, want problem+json", got)
	}
	var got Problem
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.Code != "VALIDATION_ERROR" || got.Status != http.StatusUnprocessableEntity {
		t.Fatalf("unexpected problem header: %+v", got)
	}
	if len(got.Errors) != 2 || got.Errors[0].Field != "name" || got.Errors[1].Rule != "email" {
		t.Fatalf("unexpected field errors: %+v", got.Errors)
	}
}
