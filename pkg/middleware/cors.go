package middleware

import (
	"net/http"
	"strconv"
	"strings"
)

var (
	defaultCORSAllowedMethods = []string{
		http.MethodGet,
		http.MethodPost,
		http.MethodPut,
		http.MethodPatch,
		http.MethodDelete,
		http.MethodOptions,
		http.MethodHead,
	}
	defaultCORSAllowedHeaders = []string{
		"Accept",
		"Authorization",
		"Content-Type",
		HeaderRequestID,
	}
)

// CORSConfig configures Cross-Origin Resource Sharing headers and preflight handling.
type CORSConfig struct {
	AllowedOrigins   []string
	AllowedMethods   []string
	AllowedHeaders   []string
	ExposedHeaders   []string
	AllowCredentials bool
	MaxAge           int
}

// CORS enforces the configured CORS policy and responds to preflight OPTIONS requests.
// If AllowCredentials is true, a wildcard "*" origin is never echoed back per the Fetch specification.
func CORS(cfg CORSConfig) Middleware {
	allowAll := false
	allowedOrigins := make(map[string]struct{}, len(cfg.AllowedOrigins))
	for _, origin := range cfg.AllowedOrigins {
		if origin == "*" {
			allowAll = true
			continue
		}
		allowedOrigins[origin] = struct{}{}
	}

	methods := cfg.AllowedMethods
	if len(methods) == 0 {
		methods = defaultCORSAllowedMethods
	}
	headers := cfg.AllowedHeaders
	if len(headers) == 0 {
		headers = defaultCORSAllowedHeaders
	}

	allowMethodsVal := strings.Join(methods, ", ")
	allowHeadersVal := strings.Join(headers, ", ")
	exposeHeadersVal := strings.Join(cfg.ExposedHeaders, ", ")
	maxAgeVal := ""
	if cfg.MaxAge > 0 {
		maxAgeVal = strconv.Itoa(cfg.MaxAge)
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin == "" {
				next.ServeHTTP(w, r)
				return
			}

			isPreflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
			w.Header().Add("Vary", "Origin")
			if isPreflight {
				w.Header().Add("Vary", "Access-Control-Request-Method")
				w.Header().Add("Vary", "Access-Control-Request-Headers")
			}

			allowOrigin, allowed := resolveOrigin(origin, allowAll, allowedOrigins, cfg.AllowCredentials)
			if !allowed {
				if isPreflight {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				next.ServeHTTP(w, r)
				return
			}

			w.Header().Set("Access-Control-Allow-Origin", allowOrigin)
			if cfg.AllowCredentials {
				w.Header().Set("Access-Control-Allow-Credentials", "true")
			}
			if exposeHeadersVal != "" && !isPreflight {
				w.Header().Set("Access-Control-Expose-Headers", exposeHeadersVal)
			}

			if isPreflight {
				w.Header().Set("Access-Control-Allow-Methods", allowMethodsVal)
				w.Header().Set("Access-Control-Allow-Headers", allowHeadersVal)
				if maxAgeVal != "" {
					w.Header().Set("Access-Control-Max-Age", maxAgeVal)
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func resolveOrigin(origin string, allowAll bool, allowed map[string]struct{}, allowCredentials bool) (string, bool) {
	if _, ok := allowed[origin]; ok {
		return origin, true
	}
	if allowAll && !allowCredentials {
		return "*", true
	}
	return "", false
}
