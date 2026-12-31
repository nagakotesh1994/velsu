package mcp

import (
	"context"
	"encoding/json"
	"sync"
)

// cancellationRegistry tracks in-flight MCP requests keyed by (callerScope, rawID)
// so notifications/cancelled can abort only the caller's own request and never
// cancel another caller's concurrent request that happens to reuse the same ID.
type cancellationRegistry struct {
	mu     sync.Mutex
	active map[cancelKey]context.CancelFunc
}

type cancelKey struct {
	scope string
	id    string
}

func newCancellationRegistry() *cancellationRegistry {
	return &cancellationRegistry{
		active: make(map[cancelKey]context.CancelFunc),
	}
}

// track derives a cancellable child context from parent and registers it under
// (scope, rawID). Callers must invoke cleanup() when finished.
func (r *cancellationRegistry) track(parent context.Context, scope string, rawID json.RawMessage) (ctx context.Context, cleanup func()) {
	ctx, cancel := context.WithCancel(parent)
	if len(rawID) == 0 {
		return ctx, cancel
	}
	key := cancelKey{scope: scope, id: string(rawID)}
	r.mu.Lock()
	r.active[key] = cancel
	r.mu.Unlock()

	return ctx, func() {
		r.mu.Lock()
		delete(r.active, key)
		r.mu.Unlock()
		cancel()
	}
}

// cancel cancels the in-flight request matching (scope, rawID), returning true if found.
func (r *cancellationRegistry) cancel(scope string, rawID json.RawMessage) bool {
	if len(rawID) == 0 {
		return false
	}
	key := cancelKey{scope: scope, id: string(rawID)}
	r.mu.Lock()
	fn, ok := r.active[key]
	if ok {
		delete(r.active, key)
	}
	r.mu.Unlock()
	if ok {
		fn()
	}
	return ok
}

func (r *cancellationRegistry) len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.active)
}
