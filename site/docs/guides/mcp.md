---
id: mcp
title: MCP Server Integration
---

`pkg/mcp` exposes opted-in Velsu typed routes as **Model Context Protocol (MCP)** tools over a zero-dependency JSON-RPC `2.0` HTTP endpoint (`POST /mcp` by default).

## Supported Protocol Revisions

| Revision | Constant | Capabilities |
| --- | --- | --- |
| **`2025-03-26`** (Streamable HTTP) | `mcp.ProtocolVersion20250326` | `initialize`, `ping`, `notifications/initialized`, `notifications/cancelled`, `tools/list`, `tools/call`, incoming JSON-RPC batch arrays (`MaxBatchSize`, default `32`) |
| **`2026-07-28`** (Stateless) | `mcp.ProtocolVersion20260728` | `server/discover` (`supportedProtocolVersions`, `_meta`), `_meta.protocolVersion` negotiation, `Mcp-Method`/`Mcp-Name` header checks, `resultType` (`"tool_result"` / `"error"`), no `Mcp-Session-Id`, rejects `initialize`/`ping` (`-32601`) and legacy batches (`-32600`), disconnect = cancel |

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
})
```

## Security Guarantees Enforced Today

- **Unified REST & MCP authorization:** Opted-in routes run the exact same `router.Authorizer` policies as REST. Exposing `WithMCPTool` on a non-root group with opaque raw HTTP middleware panics loudly.
- **Origin validation (DNS rebinding protection):** Untrusted, malformed, wildcard (`*`), or multiple `Origin` headers are rejected with HTTP `403 ORIGIN_FORBIDDEN`. An empty `AllowedOrigins` rejects any request carrying an `Origin` header (while allowing non-browser CLI/server clients without `Origin` unless `RequireOrigin: true`).
- **Strict JSON-RPC 2.0 parsing:** Bounded body reads (`413`), strict single-message EOF checks (trailing JSON → `-32700`), object/array/bool IDs rejected (`-32600`), and large integers like `9007199254740993` preserved byte-for-byte via `json.RawMessage`.
- **Unique tool names:** Colliding names panic at registration and fail `mcp.ValidateTools(app)`.
- **Caller-scoped cancellation:** `cancellationRegistry` keys in-flight requests by `(scope, rawID)` using `Config.CancelScope` or a SHA-256 hash of `Authorization`/`Mcp-Session-Id` so distinct callers cannot cancel each other's requests.
- **SDK Interop:** Verified against the official `github.com/modelcontextprotocol/go-sdk v1.9.1` inside `integrations/mcpsdk/`.

## Current Limitations

- `pkg/mcp` currently exposes **tools** only. Resources, URI templates, prompts, SSE progress notifications, pagination, and `stdio` transport are on the [Roadmap](/docs/roadmap).
- When requests have no `CancelScope`, `Authorization`, or `Mcp-Session-Id`, they share one empty cancel namespace.
