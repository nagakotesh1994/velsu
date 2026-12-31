package response

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// SSEEvent represents a single Server-Sent Event frame.
type SSEEvent struct {
	ID    string
	Event string
	Data  string
	Retry int // Optional reconnection delay in milliseconds (written when > 0).
}

// SSEWriter streams Server-Sent Events over an HTTP response using
// http.ResponseController for flushing.
type SSEWriter struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

// NewSSE configures w for Server-Sent Events, clears any server-wide write
// deadline when supported, sends 200 OK headers, and flushes immediately.
// It returns an error if the underlying ResponseWriter does not support flushing.
func NewSSE(w http.ResponseWriter) (*SSEWriter, error) {
	rc := http.NewResponseController(w)

	// Clear any server-wide WriteTimeout so long-lived SSE streams are not
	// terminated prematurely. Ignore ErrNotSupported (e.g. httptest.ResponseRecorder).
	if err := rc.SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return nil, fmt.Errorf("sse: failed to clear write deadline: %w", err)
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")

	w.WriteHeader(http.StatusOK)
	if err := rc.Flush(); err != nil {
		return nil, fmt.Errorf("sse: flush unsupported or failed: %w", err)
	}

	return &SSEWriter{w: w, rc: rc}, nil
}

// SetWriteDeadline sets the write deadline on the underlying connection.
// A zero time disables the deadline.
func (s *SSEWriter) SetWriteDeadline(deadline time.Time) error {
	return s.rc.SetWriteDeadline(deadline)
}

// Send writes a formatted SSEEvent frame and flushes the response.
// Line breaks in ID and Event are stripped to prevent frame injection, and
// multi-line Data values are split across multiple "data:" lines per the SSE spec.
func (s *SSEWriter) Send(ev SSEEvent) error {
	var b strings.Builder
	if ev.ID != "" {
		b.WriteString("id: ")
		b.WriteString(sanitizeSSEField(ev.ID))
		b.WriteByte('\n')
	}
	if ev.Event != "" {
		b.WriteString("event: ")
		b.WriteString(sanitizeSSEField(ev.Event))
		b.WriteByte('\n')
	}
	if ev.Retry > 0 {
		fmt.Fprintf(&b, "retry: %d\n", ev.Retry)
	}

	normalized := strings.ReplaceAll(ev.Data, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")
	for _, line := range lines {
		b.WriteString("data: ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')

	if _, err := s.w.Write([]byte(b.String())); err != nil {
		return err
	}
	return s.rc.Flush()
}

// SendJSON marshals data as compact JSON and sends it as an SSE event.
func (s *SSEWriter) SendJSON(event string, data any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return s.Send(SSEEvent{
		Event: event,
		Data:  string(raw),
	})
}

// Comment writes an SSE comment frame (useful as a keep-alive heartbeat) and flushes.
func (s *SSEWriter) Comment(text string) error {
	cleaned := sanitizeSSEField(text)
	if _, err := fmt.Fprintf(s.w, ": %s\n\n", cleaned); err != nil {
		return err
	}
	return s.rc.Flush()
}

// StreamSSE is a convenience helper that initializes an SSEWriter and invokes fn
// with the request context.
func StreamSSE(r *http.Request, w http.ResponseWriter, fn func(ctx context.Context, sse *SSEWriter) error) error {
	sse, err := NewSSE(w)
	if err != nil {
		return err
	}
	return fn(r.Context(), sse)
}

func sanitizeSSEField(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", "")
	return s
}
