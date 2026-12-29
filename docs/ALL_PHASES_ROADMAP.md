# ALL_PHASES_ROADMAP.md — Velsu Framework Roadmap

Execute one phase at a time, verifying `go vet ./...`, `go test ./...`, and `go build ./...` before moving to the next.

---

## Phase 1: Core Engine (`net/http` + Generics) — Complete
- [x] **Module Init:** Standalone `github.com/nagakotesh1994/velsu` (`go 1.24`, zero third-party dependencies).
- [x] **Response Helpers (`pkg/response`):** Buffered `JSON`, RFC 9457 Problem Details (`Problem`, `ProblemError`, `Error`, `WriteProblem`, `FromError`).
- [x] **Core Middleware (`pkg/middleware`):** `Chain`, `RequestID`, structured `slog` `Logger`, `Recover` (stack traces + `http.ErrAbortHandler` passthrough), and spec-safe `CORS`.
- [x] **Router & Generics (`pkg/router`):** `Router` wrapping `*http.ServeMux`, `Use`, isolated nested `Group`s, HTTP method helpers, `Routes()`, and generic `HandleTyped[Req, Res]` with `Empty`, `WithStatus`, `WithDisallowUnknownFields`, and body size limits.
- [x] **Root Package (`velsu.go`):** `velsu.New()`, `App` with timeouts and graceful shutdown (`Run`/`Serve`), and `velsu.Handle[Req, Res]`.
- [x] **Starter Example (`examples/basic/main.go`):** Runnable server with `/healthz`, `/api/v1` group, path param extraction, typed handlers, and graceful shutdown.

---

## Phase 2: Validation & Auto OpenAPI 3.1 — Complete
- [x] **Router Metadata (`pkg/router`):** Record `RequestType`, `ResponseType`, `SuccessStatus`, `Summary`, `Description`, `Tags`, `OperationID`, and `IsTyped` on `RouteInfo`, plus `WithSummary`, `WithDescription`, `WithTags`, `WithOperationID`, and `WithSkipValidation`.
- [x] **Validation (`pkg/validate`):** Zero-dependency struct-tag validator (`required`, `omitempty`, `min`, `max`, `oneof`, `email`, `url`) with nested/embedded struct, slice, pointer, and cycle-guard support. Wired automatically into `HandleTyped` returning RFC 9457 `422 Unprocessable Entity` (`application/problem+json`) with structured field errors.
- [x] **Auto OpenAPI 3.1 (`pkg/openapi`):** Reflect over registered routes and Go structs (supporting nested/embedded structs, slices, maps, pointers, `omitempty`, `json:"-"`, `validate` tags, and cycle guards for self-referencing types). Serve `GET /openapi.json` and toggleable offline-friendly `GET /docs` (`DisableDocs`).
- [x] **Example & Tests:** Update `examples/basic` and add thorough unit tests across `pkg/validate`, `pkg/router`, and `pkg/openapi`.

---

## Phase 3: AI-Native (`pkg/mcp`) & SSE Streaming — Complete
- [x] **MCP Adapter (`pkg/mcp`):** Expose opted-in `velsu.Handle[Req, Res]` endpoints (`velsu.WithMCPTool`) over a zero-dependency JSON-RPC 2.0 `POST /mcp` endpoint (`initialize`, `notifications/initialized`, `ping`, `tools/list`, `tools/call`), reusing the exact same Go structs, JSON Schema (`openapi.BuildStandaloneSchema`), validation, and handler invoker.
- [x] **Streaming Helpers (`pkg/response`):** Native Server-Sent Events (SSE) helper (`SSEWriter`, `NewSSE`, `Send`, `SendJSON`, `Comment`, `StreamSSE`) built on `http.ResponseController` with header-injection sanitization and multi-line framing.

---

## Phase 4: Benchmarks, Telemetry & Open-Source Polish — Complete
- [x] **Benchmarks:** Go benchmarks (`pkg/router/router_bench_test.go`) comparing `velsu` routing, middleware, and typed JSON throughput directly against raw `net/http`.
- [x] **Observability (`pkg/telemetry`):** Zero-dependency atomic HTTP metrics collector, `MetricsHandler` (Prometheus text format), `r.Pattern` cardinality protection, and optional `Hook` interface.
- [x] **Security Hardening:** Audited defaults (body limits, server timeouts, `http.ErrAbortHandler` passthrough, spec-safe CORS, request ID validation, SSE field sanitization, HTML escaping in `/docs`, error sanitization).
- [x] **Open-Source Launch:** `README.md` (with measured benchmarks), `LICENSE` (Apache 2.0), `.gitignore`, and GitHub Actions CI (`.github/workflows/ci.yml` running `go vet`, `go test -race -cover`, and `go build`).

---

## Pending / Optional Tasks
- [ ] **Canonical `LICENSE` & Git Publish:** Replace `LICENSE` with the verbatim official Apache 2.0 text (`https://www.apache.org/licenses/LICENSE-2.0.txt`), run `git init`, commit, and push to `github.com/nagakotesh1994/velsu` (verifying `go test -race -cover ./...` passes in GitHub Actions CI).
- [ ] **Optional Minimal Auth Primitives (`pkg/auth`):** Add lightweight identity context helpers, `Authenticator` interface, and RBAC middleware (`RequireRole(...)`) with zero database or token-library lock-in.
