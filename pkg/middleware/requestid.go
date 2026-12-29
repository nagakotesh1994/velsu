package middleware

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"
)

// HeaderRequestID is the canonical HTTP header name for request correlation IDs.
const HeaderRequestID = "X-Request-ID"

const maxRequestIDLen = 128

type requestIDKey struct{}

var fallbackIDSeq atomic.Uint64

// RequestID propagates an incoming X-Request-ID header (when valid) or generates
// a new random 128-bit hex identifier. It sets the response header and stores the
// ID in the request context.
func RequestID() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get(HeaderRequestID)
			if !isValidRequestID(id) {
				id = generateRequestID(r.Context())
			}

			w.Header().Set(HeaderRequestID, id)
			ctx := context.WithValue(r.Context(), requestIDKey{}, id)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RequestIDFromContext retrieves the request ID stored by the RequestID middleware.
// It returns an empty string if none is present.
func RequestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

func isValidRequestID(id string) bool {
	if id == "" || len(id) > maxRequestIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		// Allow printable ASCII excluding whitespace (0x21..0x7E) to prevent header injection.
		if c < 0x21 || c > 0x7E {
			return false
		}
	}
	return true
}

func generateRequestID(ctx context.Context) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		slog.Default().ErrorContext(ctx, "crypto/rand failed while generating request ID; using monotonic fallback", slog.Any("error", err))
		return fmt.Sprintf("fallback-%d", fallbackIDSeq.Add(1))
	}
	return hex.EncodeToString(b[:])
}
