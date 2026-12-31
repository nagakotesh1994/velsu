---
id: routing-and-groups
title: Routing & Route Groups
---

`pkg/router` wraps Go's standard `net/http.ServeMux` (Go 1.22+ method + path patterns) with isolated nested groups, unified authorization, route metadata, and an explicit freeze lifecycle.

## Method Helpers & Path Parameters

```go
app := velsu.New()

app.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
	_ = response.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
})

app.Get("/items/{id}", func(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_ = response.JSON(w, http.StatusOK, map[string]string{"id": id})
})
```

Available shorthand methods on `*router.Router` (and `*velsu.App`): `Get`, `Post`, `Put`, `Patch`, `Delete`, plus `Handle(pattern, h)` and `HandleFunc(pattern, fn)`.

## Nested, Isolated Groups

```go
api := app.Group("/api/v1")
items := api.Group("/items")
items.Get("/{id}", getItemHandler)

// Sibling groups never inherit middleware from each other.
admin := api.Group("/admin")
admin.Authorize(requireAdmin) // Transport-independent: runs on REST and MCP
```

- Root middleware registered via `app.Use(...)` executes through a lock-free `atomic.Pointer[http.Handler]` wrapper covering `404` and `405` responses too—it is never duplicated on groups.
- Group middleware snapshots at registration time, so calling `group.Use(...)` later does not mutate already-registered handlers.

## Unified `Authorizer` Policies

Unlike raw HTTP middleware, `router.Authorizer` (`func(ctx context.Context) error`) runs identically on both REST requests and opted-in MCP tool invocations:

```go
requireAdmin := func(ctx context.Context) error {
	if roleFromContext(ctx) != "admin" {
		return response.NewProblemError(http.StatusForbidden, "FORBIDDEN", "admin role required")
	}
	return nil
}

admin := app.Group("/admin")
admin.Authorize(requireAdmin)
```

Non-`*response.ProblemError` errors returned by an `Authorizer` are automatically wrapped as `403 FORBIDDEN`.

:::warning Security Guard for MCP + Raw HTTP Middleware
Registering `velsu.WithMCPTool(...)` on a non-root group that has raw HTTP middleware **panics loudly** because opaque HTTP middleware cannot execute over MCP. Express shared access control via `group.Authorize(...)` or `velsu.WithAuthorizer(...)`.

Likewise, when **root** HTTP middleware is registered (either before `HandleTyped` or added later via `app.Use(...)`), every MCP-exposed route must explicitly declare either an `Authorizer` or `velsu.WithAllowPublicMCP()`—otherwise registration panics (fail-closed) so path-based REST middleware can never be silently bypassed over `/mcp`.
:::

## Explicit Route Freezing & Mutex Safety

- `Freeze()` acquires `r.mu.Lock()` before marking the router tree frozen so no in-flight registration can finish after `Freeze()` returns, and panics on any subsequent `Handle`, `HandleFunc`, `HandleTyped`, `Use`, `Group`, or `Authorize` call.
- Called automatically on first `ServeHTTP`, `App.Serve`, first `/openapi.json` build, and first `/mcp` request so REST, OpenAPI, and MCP never drift out of sync.
- Check state with `app.IsFrozen()`.
- Route registration uses `defer r.mu.Unlock()` so even a recovered duplicate-route panic leaves the router usable.

## Inspecting Registered Routes

`app.Routes()` returns a defensive copy of `[]router.RouteInfo` (including cloned `Tags`).
