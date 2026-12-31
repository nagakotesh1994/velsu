---
id: intro
title: Overview
sidebar_label: Overview
---

**Velsu** (`github.com/nagakotesh1994/velsu`) is a standalone, **zero-dependency**, type-safe, AI-native Go API framework built directly on the standard `net/http` library.

Named after Lord Kartikeya's *Shakti Vel* spear—focused, fast, and minimal.

## Project Status

:::info Pre-Release / Active Development
Velsu is currently **pre-release software** licensed under **Apache 2.0**. Core Phases 1–4, the security hardening batch (`V-001`–`V-012`), and the dual-version MCP engine are committed at `97234ac` and passing `go vet`, `go test -race -cover`, and `go build` in GitHub Actions CI. `pkg/migrate`, `cmd/velsu`, and `integrations/migrate-tests` exist in the current local working tree (pending commit/push).
:::

## Design Philosophy

1. **Zero-Dependency Core:** Root `go.mod` has **0 external `require` entries**. Every core package uses only the Go standard library (`net/http`, `database/sql`, `io/fs`, `embed`, `encoding/json`, `log/slog`, `reflect`, `crypto/rand`, `crypto/sha256`, `flag`).
2. **One Contract, Many Outputs:** A single Go request/response struct with `validate` tags drives JSON decoding, registration-time tag checks (`validate.CompileType`), runtime RFC 9457 `422` validation, OpenAPI `3.1.0` schemas, and MCP tool JSON Schemas (`$defs`).
3. **Security & Explicit Lifecycles First:**
   - Unified `Authorizer` policies enforce identical access rules on both REST and MCP.
   - `Freeze()` locks routes on first serve, OpenAPI build, or MCP request so metadata cannot drift.
   - Mandatory MCP `Origin` allowlist validation prevents DNS rebinding.
   - Non-`ProblemError` errors are sanitized to `500 INTERNAL_ERROR` so secrets never leak to HTTP/MCP clients.
4. **Separate Heavy Integrations:** Third-party database drivers, SDK tests, and future adapters live in isolated Go modules under `integrations/` so downstream apps pay only for what they import.

## Honest Positioning

Velsu is **not** a drop-in Gin or Fiber clone, and we do not claim to be "faster than every Go framework." Our separate benchmark comparisons show:
- Static and path-parameter routing sit close to raw `net/http.ServeMux` with **0 extra allocations**.
- On validated JSON `POST` workloads, mature libraries like Echo and Gin (using pre-compiled `validator/v10` caches) are currently faster because Velsu's `pkg/validate` hasn't been compiled/cached yet—see [Testing & Benchmarks](/docs/tutorials/testing-and-benchmarks).
- Velsu is optimized for **API-first Go services** that want zero third-party core dependencies, built-in RFC 9457 errors, OpenAPI 3.1, MCP tools, SSE streaming, and clean modular architecture.

## Next Steps

- [Install Velsu](/docs/getting-started/installation)
- [Build your first server in 2 minutes](/docs/getting-started/quickstart)
- [Follow the step-by-step Tutorials](/docs/tutorials/first-json-api)
- [Review the Roadmap](/docs/roadmap)
