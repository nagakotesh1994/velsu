package middleware

import (
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/nagakotesh1994/velsu/pkg/response"
)

// Recover catches panics from downstream handlers, logs the panic value and stack
// trace via log/slog, and writes an HTTP 500 RFC 7807 Problem Details response when
// headers have not yet been sent. Per net/http semantics, http.ErrAbortHandler is re-panicked.
func Recover(logger *slog.Logger) Middleware {
	if logger == nil {
		logger = slog.Default()
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sw, ok := w.(*statusWriter)
			if !ok {
				sw = newStatusWriter(w)
			}

			defer func() {
				rec := recover()
				if rec == nil {
					return
				}
				if rec == http.ErrAbortHandler {
					panic(rec)
				}

				attrs := []any{
					slog.Any("panic", rec),
					slog.String("method", r.Method),
					slog.String("path", r.URL.Path),
					slog.String("stack", string(debug.Stack())),
				}
				if reqID := RequestIDFromContext(r.Context()); reqID != "" {
					attrs = append(attrs, slog.String("request_id", reqID))
				}
				logger.ErrorContext(r.Context(), "panic recovered", attrs...)

				if !sw.wroteHeader {
					if err := response.Error(sw, http.StatusInternalServerError, "INTERNAL_ERROR", "an internal error occurred"); err != nil {
						logger.ErrorContext(r.Context(), "failed to write panic recovery response", slog.Any("error", err))
					}
				}
			}()

			next.ServeHTTP(sw, r)
		})
	}
}
