---
id: contributing
title: Contributing
---

Start with the [design principles](https://github.com/nagakotesh1994/velsu/blob/main/docs/DESIGN_PRINCIPLES.md). Make the common path easy to write, read and debug in an ordinary Go editor. AI tools are optional.

## Core Rules

1. **Keep core `go.mod` at 0 external dependencies.** Third-party packages (DB drivers, SDKs, telemetry exporters) must live in separate Go modules under `integrations/<name>/go.mod`.
2. **No silent error swallowing.** Log unexpected write/server errors with `log/slog` and sanitize non-`ProblemError` messages returned to HTTP/MCP clients.
3. **Write failure-path regression tests.** Every bug fix needs a test that reproduces the defect (unauthorized access, malformed JSON, boundary values, duplicate registrations, panic recovery, concurrency).
4. **Update docs alongside API changes.** Keep `site/docs/` snippets matched strictly to real exported symbols.

## Local Verification Commands

```bash
# Core module (0 external deps)
go vet ./...
go test -race -cover ./...   # use `go test -cover ./...` on Windows without GCC
go build ./...

# Isolated integration test modules
(cd integrations/mcpsdk && go test -v ./...)
(cd integrations/migrate-tests && go vet ./... && go test -v -cover ./...)

# Documentation site
cd site
npm ci
npm run typecheck
npm run build
```

## License

Velsu is licensed under the [Apache License 2.0](https://github.com/nagakotesh1994/velsu/blob/main/LICENSE).
