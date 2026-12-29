// Package response provides JSON and RFC 9457 Problem Details HTTP response helpers.
package response

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
)

const (
	contentTypeJSON    = "application/json; charset=utf-8"
	contentTypeProblem = "application/problem+json; charset=utf-8"
)

// FieldError describes a single validation failure for an input field.
type FieldError struct {
	Field   string `json:"field"`
	Rule    string `json:"rule"`
	Message string `json:"message"`
}

// Problem represents an RFC 9457 Problem Details error payload
// (superseding RFC 7807).
type Problem struct {
	Type     string       `json:"type,omitempty"`
	Title    string       `json:"title"`
	Status   int          `json:"status"`
	Code     string       `json:"code,omitempty"`
	Detail   string       `json:"detail,omitempty"`
	Instance string       `json:"instance,omitempty"`
	Errors   []FieldError `json:"errors,omitempty"`
}

// ProblemError is an error carrying an HTTP Problem Details payload.
// Return it from typed handlers to control the HTTP status code and client-facing message.
type ProblemError struct {
	Problem Problem
	Err     error
}

// Error implements the error interface.
func (e *ProblemError) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	if e.Problem.Detail != "" {
		return e.Problem.Detail
	}
	if e.Problem.Title != "" {
		return e.Problem.Title
	}
	return http.StatusText(e.Problem.Status)
}

// Unwrap returns the wrapped cause, if any.
func (e *ProblemError) Unwrap() error {
	return e.Err
}

// NewProblemError constructs a client-facing ProblemError with the given status, code, and detail.
func NewProblemError(status int, code, detail string) *ProblemError {
	return &ProblemError{
		Problem: Problem{
			Title:  statusTitle(status),
			Status: status,
			Code:   code,
			Detail: detail,
		},
	}
}

// NewValidationError constructs an RFC 9457 422 Unprocessable Entity ProblemError
// carrying structured per-field validation errors.
func NewValidationError(errs []FieldError) *ProblemError {
	copied := make([]FieldError, len(errs))
	copy(copied, errs)
	return &ProblemError{
		Problem: Problem{
			Title:  statusTitle(http.StatusUnprocessableEntity),
			Status: http.StatusUnprocessableEntity,
			Code:   "VALIDATION_ERROR",
			Detail: "request validation failed",
			Errors: copied,
		},
	}
}

// WrapProblemError constructs a ProblemError that preserves an internal cause for logging
// without exposing the internal error message in the serialized Problem payload.
func WrapProblemError(status int, code, detail string, err error) *ProblemError {
	pe := NewProblemError(status, code, detail)
	pe.Err = err
	return pe
}

// JSON encodes data as JSON and writes it with the given HTTP status code.
// Encoding happens into a buffer before headers are written so serialization errors
// never produce a truncated response with a 2xx status.
func JSON(w http.ResponseWriter, status int, data any) error {
	if status == http.StatusNoContent || status == http.StatusNotModified {
		w.WriteHeader(status)
		return nil
	}

	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(data); err != nil {
		return err
	}

	w.Header().Set("Content-Type", contentTypeJSON)
	w.WriteHeader(status)
	_, err := w.Write(buf.Bytes())
	return err
}

// Error writes an RFC 9457 Problem Details JSON response.
func Error(w http.ResponseWriter, status int, code, detail string) error {
	return WriteProblem(w, Problem{
		Title:  statusTitle(status),
		Status: status,
		Code:   code,
		Detail: detail,
	})
}

// WriteProblem serializes a Problem payload with application/problem+json content type.
func WriteProblem(w http.ResponseWriter, p Problem) error {
	if p.Status == 0 {
		p.Status = http.StatusInternalServerError
	}
	if p.Title == "" {
		p.Title = statusTitle(p.Status)
	}

	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(p); err != nil {
		return err
	}

	w.Header().Set("Content-Type", contentTypeProblem)
	w.WriteHeader(p.Status)
	_, err := w.Write(buf.Bytes())
	return err
}

// FromError writes a Problem Details response derived from err.
// If err contains a *ProblemError, its Problem is written; otherwise a generic
// 500 Internal Server Error is returned so internal details are not leaked.
func FromError(w http.ResponseWriter, err error) error {
	var pe *ProblemError
	if errors.As(err, &pe) {
		return WriteProblem(w, pe.Problem)
	}
	return Error(w, http.StatusInternalServerError, "INTERNAL_ERROR", "an internal error occurred")
}

func statusTitle(status int) string {
	if text := http.StatusText(status); text != "" {
		return text
	}
	return "Error"
}
