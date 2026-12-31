---
id: mcp
title: MCP Server Integration
---

`pkg/mcp` exposes opted-in Velsu typed routes as **Model Context Protocol (MCP)** tools over a zero-dependency JSON-RPC `2.0` HTTP endpoint (`POST /mcp` by default).

## Supported Protocol Revisions

| Revision | Constant | Capabilities |
| --- | --- | --- |
| **`2025-03-26`** (Streamable HTTP) | `mcp.ProtocolVersion20250326` | `initialize`, `ping`, `notifications/initialized`, `notifications/cancelled`, `tools/list`, `tools/call`, incoming JSON-RPC batch arrays (`MaxBatchSize`, default `32`) |
| **`2026-07-28`** (Stateless) | `mcp.ProtocolVersion20260728` | `server/discover` (`supportedProtocolVersions`, `_meta`), `_meta.protocolVersion` negotiation (rejects conflicting header vs `_meta` versions with `-32602`), `Mcp-Method`/`Mcp-Name` header checks, `resultType` (`"tool_result"` / `"error"`), no `Mcp-Session-Id`, rejects `initialize`/`ping` (`-32601`) and legacy batches (`-32600`), disconnect = cancel |

## Registering & Securing `POST /mcp`

```go
mcp.Register(app, mcp.Config{
	Name:           "items-mcp",
	Version:        "0.2.0",
	AllowedOrigins: []string{"https://app.example.com"},
	RequireOrigin:  false, // true rejects requests without Origin header
	MaxBodyBytes:   1 << 20,
	MaxBatchSize:   32,
	Authenticator: func(r *http.Request) (context.Context, error) {
		// Validate bearer token / API key; return 401 on error.
		return r.Context(), nil
	},
	ToolAuthorizer: func(ctx context.Context, toolName string) error {
		// Optional per-tool permission gate.
		return nil
	},
	CancelScope: func(ctx context.Context) string {
		// Return a verified principal/session key to enable notifications/cancelled.
		// Returning "" (or leaving nil) disables cross-request cancellation for anonymous callers.
		return ""
	},
	Observer: metrics, // Optional *telemetry.Collector for MCP tool outcome metrics
})
```

## Security Guarantees Enforced Today

- **Unified REST & MCP authorization:** Opted-in routes run the exact same `router.Authorizer` policies as REST. Exposing `WithMCPTool` on a non-root group with opaque raw HTTP middleware panics loudly. When root HTTP middleware is registered (before or after route registration), MCP tools must declare either an `Authorizer` or explicit `velsu.WithAllowPublicMCP()`.
- **Origin validation (DNS rebinding protection):** Untrusted, malformed, wildcard (`*`), or multiple `Origin` headers are rejected with HTTP `403 ORIGIN_FORBIDDEN`. An empty `AllowedOrigins` rejects any request carrying an `Origin` header (while allowing non-browser CLI/server clients without `Origin` unless `RequireOrigin: true`).
- **Strict JSON-RPC 2.0 & version parsing:** Bounded body reads (`413`), strict single-message EOF checks (trailing JSON → `-32700`), object/array/bool IDs rejected (`-32600`), contradictory `MCP-Protocol-Version` header vs `_meta.protocolVersion` rejected (`-32602`), and large integers like `9007199254740993` preserved byte-for-byte via `json.RawMessage`.
- **Unique tool names & object `inputSchema`:** Colliding names panic at registration and fail `mcp.ValidateTools(app)`. Non-object request types (scalars, slices, arrays) are wrapped under `{"type":"object","properties":{"value":...},"required":["value"],"additionalProperties":false}` and unwrapped identically at invocation.
- **Trusted cancellation scope & duplicate-ID safety:** `cancellationRegistry` derives cancellation scope **strictly** from `Config.CancelScope(ctx)` (raw `Authorization`/`Mcp-Session-Id` headers are never hashed, and anonymous callers cannot cancel each other's calls). Duplicate active `(scope, rawID)` pairs are rejected with `-32600`, entries are bounded (`4096` max, `10m` TTL), and monotonic generation checks ensure stale cleanup never deletes a newer active entry. Per-request HTTP disconnect cancellation always remains active.
- **Application-layer observability:** Passing `metrics` (`*telemetry.Collector`) as `Config.Observer` records bounded MCP tool outcomes (`ok`, `invalid`, `denied`, `canceled`, `timeout`, `unknown_tool`, `internal`) separately from HTTP `2xx` status codes.
- **SDK Interop:** Verified against the official `github.com/modelcontextprotocol/go-sdk v1.9.1` inside `integrations/mcpsdk/`.

## Current Limitations

- `pkg/mcp` currently exposes **tools** only. Resources, URI templates, prompts, SSE progress notifications, pagination, and `stdio` transport are on the [Roadmap](/docs/roadmap).
- Anonymous callers (when `CancelScope` is nil or returns `""`) do not support cross-request `notifications/cancelled`; only per-request HTTP disconnect cancellation applies.
