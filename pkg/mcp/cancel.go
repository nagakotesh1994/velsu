package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

const (
	defaultMaxActiveCancels = 4096
	defaultCancelTTL        = 10 * time.Minute
)

var (
	errDuplicateRequestID = errors.New("mcp: duplicate active request id")
	errCancelRegistryFull = errors.New("mcp: active request limit reached")
)

// cancellationRegistry tracks in-flight MCP requests keyed by (trustedScope, rawID)
// so notifications/cancelled can abort only the caller's own request and never
// cancel another caller's concurrent request that happens to reuse the same ID.
// Each registration carries a unique monotonic generation so deferred cleanup
// never removes a newer entry sharing the same key.
type cancellationRegistry struct {
	mu        sync.Mutex
	active    map[cancelKey]cancelEntry
	nextGen   uint64
	maxActive int
	ttl       time.Duration
	now       func() time.Time
}

type cancelKey struct {
	scope string
	id    string
}

type cancelEntry struct {
	gen       uint64
	cancel    context.CancelFunc
	expiresAt time.Time
}

func newCancellationRegistry() *cancellationRegistry {
	return &cancellationRegistry{
		active:    make(map[cancelKey]cancelEntry),
		maxActive: defaultMaxActiveCancels,
		ttl:       defaultCancelTTL,
		now:       time.Now,
	}
}

func (r *cancellationRegistry) pruneExpiredLocked(now time.Time) {
	for k, e := range r.active {
		if !e.expiresAt.IsZero() && !now.Before(e.expiresAt) {
			delete(r.active, k)
			e.cancel()
		}
	}
}

// track derives a cancellable child context from parent and registers it under
// (scope, rawID) when trackable (non-empty scope and rawID). Duplicate active
// IDs within the same scope are rejected instead of overwriting existing entries.
func (r *cancellationRegistry) track(parent context.Context, scope string, rawID json.RawMessage) (ctx context.Context, cleanup func(), err error) {
	if scope == "" || len(rawID) == 0 {
		ctx, cancel := context.WithCancel(parent)
		return ctx, cancel, nil
	}

	now := r.now()
	key := cancelKey{scope: scope, id: string(rawID)}

	r.mu.Lock()
	if cur, exists := r.active[key]; exists {
		if !cur.expiresAt.IsZero() && !now.Before(cur.expiresAt) {
			delete(r.active, key)
			cur.cancel()
		} else {
			r.mu.Unlock()
			return nil, nil, errDuplicateRequestID
		}
	}
	if len(r.active) >= r.maxActive {
		r.pruneExpiredLocked(now)
	}
	if len(r.active) >= r.maxActive {
		r.mu.Unlock()
		return nil, nil, errCancelRegistryFull
	}

	ctx, cancel := context.WithCancel(parent)
	r.nextGen++
	gen := r.nextGen
	r.active[key] = cancelEntry{
		gen:       gen,
		cancel:    cancel,
		expiresAt: now.Add(r.ttl),
	}
	r.mu.Unlock()

	return ctx, func() {
		r.mu.Lock()
		if cur, ok := r.active[key]; ok && cur.gen == gen {
			delete(r.active, key)
		}
		r.mu.Unlock()
		cancel()
	}, nil
}

// cancel cancels the in-flight request matching (scope, rawID), returning true if found.
// Empty/anonymous scopes are never eligible for cross-request cancellation.
func (r *cancellationRegistry) cancel(scope string, rawID json.RawMessage) bool {
	if scope == "" || len(rawID) == 0 {
		return false
	}
	key := cancelKey{scope: scope, id: string(rawID)}
	r.mu.Lock()
	entry, ok := r.active[key]
	if ok {
		delete(r.active, key)
	}
	r.mu.Unlock()
	if ok {
		entry.cancel()
	}
	return ok
}

func (r *cancellationRegistry) len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.active)
}
