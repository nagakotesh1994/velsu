package response

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type nonFlushingWriter struct {
	header http.Header
	status int
}

func (n *nonFlushingWriter) Header() http.Header         { return n.header }
func (n *nonFlushingWriter) Write(p []byte) (int, error) { return len(p), nil }
func (n *nonFlushingWriter) WriteHeader(code int)        { n.status = code }

func TestSSEWriter(t *testing.T) {
	rec := httptest.NewRecorder()
	sse, err := NewSSE(rec)
	if err != nil {
		t.Fatalf("NewSSE: %v", err)
	}

	if got := rec.Header().Get("Content-Type"); got != "text/event-stream; charset=utf-8" {
		t.Fatalf("got Content-Type %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("got Cache-Control %q", got)
	}
	if got := rec.Header().Get("X-Accel-Buffering"); got != "no" {
		t.Fatalf("got X-Accel-Buffering %q", got)
	}

	if err := sse.Send(SSEEvent{
		ID:    "1\ninjected",
		Event: "message\r\nfake",
		Retry: 3000,
		Data:  "line one\nline two\r\nline three",
	}); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if err := sse.SendJSON("chunk", map[string]string{"delta": "hi"}); err != nil {
		t.Fatalf("SendJSON: %v", err)
	}
	if err := sse.Comment("keepalive\nline"); err != nil {
		t.Fatalf("Comment: %v", err)
	}

	want := strings.Join([]string{
		"id: 1injected",
		"event: messagefake",
		"retry: 3000",
		"data: line one",
		"data: line two",
		"data: line three",
		"",
		"event: chunk",
		"data: {\"delta\":\"hi\"}",
		"",
		": keepaliveline",
		"",
		"",
	}, "\n")
	if got := rec.Body.String(); got != want {
		t.Fatalf("got body:\n%q\nwant:\n%q", got, want)
	}
}

func TestSSENonFlushingWriterReturnsError(t *testing.T) {
	nw := &nonFlushingWriter{header: make(http.Header)}
	_, err := NewSSE(nw)
	if err == nil {
		t.Fatal("expected error for non-flushing ResponseWriter")
	}
	if !errors.Is(err, http.ErrNotSupported) {
		t.Fatalf("expected error wrapping http.ErrNotSupported, got %v", err)
	}
}

func TestStreamSSE(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/events", nil)

	err := StreamSSE(req, rec, func(ctx context.Context, sse *SSEWriter) error {
		return sse.Send(SSEEvent{Event: "done", Data: "ok"})
	})
	if err != nil {
		t.Fatalf("StreamSSE: %v", err)
	}
	if !strings.Contains(rec.Body.String(), "event: done\ndata: ok\n\n") {
		t.Fatalf("unexpected stream output: %q", rec.Body.String())
	}
}

type deadlineWriter struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (d *deadlineWriter) SetWriteDeadline(t time.Time) error {
	d.deadlines = append(d.deadlines, t)
	return nil
}

func TestSSEClearsWriteDeadline(t *testing.T) {
	dw := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
	sse, err := NewSSE(dw)
	if err != nil {
		t.Fatalf("NewSSE: %v", err)
	}
	if len(dw.deadlines) != 1 || !dw.deadlines[0].IsZero() {
		t.Fatalf("expected NewSSE to clear write deadline with zero time, got %v", dw.deadlines)
	}

	custom := time.Now().Add(5 * time.Second)
	if err := sse.SetWriteDeadline(custom); err != nil {
		t.Fatalf("SetWriteDeadline: %v", err)
	}
	if len(dw.deadlines) != 2 || !dw.deadlines[1].Equal(custom) {
		t.Fatalf("expected custom deadline %v, got %v", custom, dw.deadlines)
	}
}
