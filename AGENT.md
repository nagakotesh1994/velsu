# AGENT.md — Velsu Go Web Framework

> **Project:** `Velsu` (`github.com/nagakotesh1994/velsu`) — a standalone, reusable, high-performance open-source Go web framework built on the standard `net/http` library.
> **Origin:** Named after Lord Kartikeya's divine *Shakti Vel* spear—symbolizing focus, speed, and depth of knowledge.
> **Status:** Phases 1–4 complete. Open-source ready (`github.com/nagakotesh1994/velsu`). Optional `pkg/auth` remains available if needed.

## 1. Prime Directives for AI Agents
- **Framework Only:** This repository contains **only** the reusable `velsu` Go framework and small runnable examples (`examples/`). Do **not** add application-specific business logic, frontend monorepos, or Dockerfiles here.
- **Zero-Dependency Core:** Build Velsu strictly on Go's standard library (`net/http`, `context`, `encoding/json`, `log/slog`, `reflect`). Do **not** add third-party web frameworks or heavy dependencies to core packages.
- **Type-Safe & AI-Native:** Leverage Go generics for handlers (`velsu.Handle[Req, Res]`), validate inputs automatically from struct tags, auto-generate OpenAPI 3.1 schemas from Go structs, and design clean metadata hooks for MCP (Model Context Protocol) tool exposure.
- **Consistent Branding & Module Path:** Always use module path `github.com/nagakotesh1994/velsu` and package name `velsu` (`velsu.New()`, `velsu.Router`, `velsu.Middleware`, `velsu.Handle`).

## 2. Technology Stack
- **Language:** Go `1.24+` (enhanced `net/http.ServeMux` routing, generics, generic type aliases)
- **Packages:** `velsu` (root), `pkg/router`, `pkg/middleware`, `pkg/response`, `pkg/validate`, `pkg/openapi`, `pkg/mcp`, `pkg/telemetry`
- **Logging:** Structured logging via standard `log/slog`
- **Error Format:** RFC 9457 Problem Details (`application/problem+json`, superseding RFC 7807)

## 3. Coding Conventions
- Keep interfaces small and idiomatic.
- Always propagate `context.Context` as the first parameter for handlers and framework hooks.
- Never silently swallow errors; log unexpected server/write errors via `slog` and sanitize internal error messages returned to HTTP clients.
- Write table-driven unit tests (`*_test.go`) alongside every package.
- Run `go vet ./...`, `go test ./...` (and `-race` when CGO is available), and `go build ./...` before finishing any phase.

## 4. Phase Order
1. **Phase 1 (Complete):** Core Engine (`velsu`, `pkg/router`, `pkg/middleware`, `pkg/response`, `examples/basic`).
2. **Phase 2 (Complete):** Validation (`pkg/validate` with RFC 9457 `422` errors) & Auto OpenAPI 3.1 (`pkg/openapi`).
3. **Phase 3 (Complete):** AI-Native (`pkg/mcp`) & SSE Streaming (`pkg/response`).
4. **Phase 4 (Complete):** Benchmarks (`*_bench_test.go`), `pkg/telemetry`, security audit, `README.md`, `LICENSE` (Apache 2.0), and GitHub Actions CI.
5. **Optional:** Minimal `pkg/auth` interfaces & RBAC middleware.

## 5. Out of Scope
- Application-specific domain code or databases.
- Frontend monorepos or client scaffolds.
- Docker / Kubernetes manifests.
