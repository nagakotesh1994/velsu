package middleware

import (
	"context"
	"strings"
	"sync/atomic"
)

type routeScopeKey struct{}

// routeScope holds the canonical matched route pattern shared across all
// context clones created via r.WithContext(...) during a single request.
type routeScope struct {
	pattern atomic.Pointer[string]
	onMatch func(route string)
}

// WithRouteScope attaches a request-scoped canonical route holder to ctx.
// Any subsequent r.WithContext(...) clone inherits the same pointer so an
// outer telemetry collector always observes the matched route (OBS-02).
// If onMatch is non-nil, it is invoked once when the router selects a route (OBS-01).
func WithRouteScope(ctx context.Context, onMatch func(route string)) context.Context {
	return context.WithValue(ctx, routeScopeKey{}, &routeScope{onMatch: onMatch})
}

// SetRoutePattern publishes the canonical matched route pattern into ctx and
// invokes any registered onMatch callback. Leading HTTP methods (e.g. "GET ")
// are stripped so labels contain only the route template.
func SetRoutePattern(ctx context.Context, pattern string) {
	scope, ok := ctx.Value(routeScopeKey{}).(*routeScope)
	if !ok || scope == nil || pattern == "" {
		return
	}
	clean := normalizePatternPath(pattern)
	scope.pattern.Store(&clean)
	if scope.onMatch != nil {
		scope.onMatch(clean)
	}
}

// RoutePatternFromContext returns the canonical matched route pattern published
// into ctx, or "" if no route has been matched yet.
func RoutePatternFromContext(ctx context.Context) string {
	scope, ok := ctx.Value(routeScopeKey{}).(*routeScope)
	if !ok || scope == nil {
		return ""
	}
	p := scope.pattern.Load()
	if p == nil {
		return ""
	}
	return *p
}

func normalizePatternPath(pattern string) string {
	if _, path, ok := strings.Cut(pattern, " "); ok {
		return strings.TrimSpace(path)
	}
	return pattern
}
