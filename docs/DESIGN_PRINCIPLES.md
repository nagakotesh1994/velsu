# Velsu design principles

Velsu is a developer-first Go framework. Our goal is to make it easy for anyone to turn an idea into a working application, understand each line and change it confidently. A developer should be able to add a route or adjust a business rule with their editor, the Go compiler and the docs.

## How we design APIs

1. **Start with the code a developer writes.** Sketch a small application before adding an abstraction. Common tasks should take few steps, with consistent names and predictable defaults.
2. **Use ordinary Go.** Prefer named functions, method values, structs and explicit dependencies. Let type inference, compiler errors, autocomplete and GoDoc teach the API. Avoid controller discovery, hidden global state and reflection-based invocation.
3. **Keep business decisions visible.** Velsu can decode, validate, serialize and describe a request. The application owns authorization policies, business rules, storage and side effects. Never hide database queries behind field access.
4. **Make the simple path easy to debug.** Show where a request goes, what can fail and how to handle the failure. Keep standard HTTP handlers available alongside typed handlers.
5. **Protect performance.** Prepare reusable metadata at registration where practical. Avoid extra request-time work, reflection and allocation. Measure time, bytes and allocations against equivalent code before merging a change to a hot path.
6. **Make AI optional.** A normal HTTP service needs no model, account, agent or API key. MCP tools are explicit opt-ins. Keep shared authorization intact when exposing a handler through another transport.
7. **Keep the framework accessible.** Preserve the Apache 2.0 license and standard-library-only Go core. Keep third-party integrations in separate modules. Never require a paid service to run the basic examples.
8. **Respect existing applications.** Prefer additive changes. Document compatibility changes and migration steps. Avoid forcing users to rewrite working routes.
9. **Teach through working examples.** Show a small complete program, a successful request and a failure with the expected output. Keep examples aligned with the released or explicitly identified development version.
10. **Design for real needs.** Borrow useful ideas from other frameworks, then test them against Go conventions. If a feature costs more effort to understand than the problem it solves, simplify it or leave it out.

## Example decision: typed routes

```go
api := app.Group("/api/v1")
velsu.Get(api, "/items", items.Index)
velsu.Post(api, "/items", items.Store)
```

Here `items` is an ordinary Go value. The helpers combine method and path at registration, then call `velsu.Handle`. They do not inspect the controller or add a dispatch layer. For direct access to `r.PathValue`, use a standard handler such as `api.Get("/items/{id}", items.Show)`.

## Review checklist

- Can someone find this feature through autocomplete and use it without an AI assistant?
- Does the example show what the developer writes, what the framework does and how to recover from a mistake?
- Are the behavior, defaults, errors and compatibility implications clear?
- Do tests cover successful and failing requests, authorization and relevant concurrency behavior?
- For performance-sensitive changes, what do equivalent baseline and candidate benchmarks show?

Run `go test . -run '^$' -bench '^BenchmarkTypedRoutes$' -benchmem -count=10` to compare the typed helpers with `Handle`. Run `go test ./pkg/router -run '^$' -bench . -benchmem -count=10` for routing and middleware baselines. Compare repeated runs on the same machine and Go version. Investigate regressions before merging.
