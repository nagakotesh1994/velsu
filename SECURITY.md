# Security Policy

## Supported Versions

Velsu is pre-release (`main` branch, tested on Go `1.26` and `1.27` with `-race` in CI). Root `go.mod` requires **Go `1.26+`** and maintains **zero third-party Go module dependencies in the core runtime**.

## Reporting a Vulnerability

Please **do not** open a public GitHub issue for security vulnerabilities.
Report vulnerabilities privately via GitHub Security Advisories on `https://github.com/nagakotesh1994/velsu/security/advisories/new` (or contact the maintainer directly with reproduction steps and affected commit SHA).

## Security Model & Safe Defaults

- **Core dependency claim:** Velsu's root `go.mod` uses strictly the Go standard library. Interoperability and real database driver tests live in isolated modules under `integrations/*/go.mod`.
- **REST & MCP Authorization (`Authorizer`):**
  - Use `group.Authorize(...)` or `velsu.WithAuthorizer(...)` for transport-independent access control enforced identically on REST and MCP before decoding/invoking handlers.
  - Exposing `WithMCPTool` on a group with raw HTTP middleware panics at registration.
  - When root HTTP middleware is registered (before or after route registration), MCP-exposed routes must declare either an `Authorizer` or explicit `velsu.WithAllowPublicMCP()`.
  - `Origin` allowlist checks protect against DNS rebinding—they do **not** authenticate callers. Wire `mcp.Config.Authenticator` and `ToolAuthorizer` for protected MCP servers.
- **MCP Cancellation (`CancelScope`):**
  - Cross-request `notifications/cancelled` is active **only** when `mcp.Config.CancelScope(ctx)` returns a verified principal/session binding. Raw `Authorization` / `Mcp-Session-Id` headers are never hashed as scope.
  - Anonymous/unbound callers keep per-request HTTP disconnect cancellation only.
- **Cookies vs. Bearer / API Keys:**
  - Applications authenticating state-changing routes with browser cookies must enforce CSRF protection (e.g., SameSite cookies + CSRF token). CORS alone is not CSRF protection.
- **Admin & Diagnostics Privacy:**
  - Mount `/metrics`, `/readyz`, `/startupz`, `/livez`, `/openapi.json`, and `/docs` on a private admin listener or behind authentication in production.
  - Health responses omit DSNs, credentials, and stack traces by default.
- **Database Migrations:**
  - Never run `migrate:fresh` against production data. Production requires both `--force` and `--allow-destructive`.
  - Use `migrate.RedactDSN(dsn)` when logging DSNs.
  - **SQLite lease contract (`H-01`):** Velsu enforces single-runner maintenance semantics on SQLite using an atomic `<tableName>_lock` lease table (`sqliteLockLease = 5m`). Pre/post ownership checks (`VerifyAndRenew` and transactional commit fencing) catch expired/replaced leases loudly with `ErrLockLost`, but cannot undo already-committed side effects inside a user callback or single blocking non-transactional SQL statement that overruns the lease window. Keep individual non-transactional SQLite migrations and seed callbacks bounded within the lease duration.

## Known Limitations

- Pre-release software: no independent third-party penetration test has been performed.
- Optional features (OAuth2, Passkeys, Argon2, rate limiting, distributed tracing exporters, MongoDB) are intentionally outside core `go.mod`.
- Do not invent custom cryptography/JWT/OAuth implementations in application code; use vetted libraries in your application or isolated integration modules.
