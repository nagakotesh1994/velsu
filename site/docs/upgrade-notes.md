---
title: Upgrade notes
---

These changes are on `main` and have not been tagged as a release. Velsu still requires Go 1.26 or newer. Use a patched Go toolchain and rebuild your application when updating Go.

## Shorter typed routes

The new method helpers are optional. Update to the development version with `go get github.com/nagakotesh1994/velsu@main` to try them.

```go
// Existing registration
velsu.Handle(api, "POST /items", items.Store)

// Equivalent replacement
velsu.Post(api, "/items", items.Store)
```

Choose one form per route. All existing handler options work with the helpers. Plain HTTP methods such as `api.Get` keep their original signatures. See the [complete controller example](/docs/guides/typed-handlers).

### Optional URL inputs and resources

Use [`WithParams()` and resource routes](/docs/guides/routing-and-groups#typed-path-and-query-inputs) for typed path and query parameters. Choose `body:"json"` on a separate struct field for requests that also contain JSON. URL binding is HTTP-only. Keep JSON handlers for shared MCP tools.

## Check health probe names before deploying

**Duplicate names now panic during registration.** Previously, a second check could overwrite the first result in the readiness response. Give every check in a registry a unique name, even if one is optional.

```go
probes := health.New(logger)
probes.Register("primary-db", true, time.Second, primary.PingContext)
probes.Register("replica-db", false, time.Second, replica.PingContext)
probes.SetStarted(true)
```

Here `primary` and `replica` are separate `*sql.DB` pools. If a shutdown begins while a check is running, `/readyz` now returns HTTP 503 with status `draining`. Calling `SetStarted(false)` during a check also produces HTTP 503, with status `starting`.

## Review numeric validation and generated clients

```go
type Product struct {
    Price  float64           `json:"price" validate:"min=.5,max=+2"`
    Weight float64           `json:"weight" validate:"oneof=1.0 2e1"`
    Labels map[string]string `json:"labels" validate:"min=1,max=3"`
}
```

- **Numeric choices** compare by value. Both `1` and `20` pass the weight rule. String choices still require an exact match.
- **Float bounds** such as `.5` and `+2` generate valid JSON numbers. This prevents those tags from breaking schema serialization.
- **Map sizes** appear as `minProperties` and `maxProperties`. The labels rule already enforced one to three keys at runtime.
- **Unsigned choices** above the signed 64-bit range now appear as JSON numbers. Clients handling large IDs should use a parser that preserves integer precision.

If you generate clients or cache tool definitions, refresh `/openapi.json` and MCP `tools/list` after deployment. Compare the changed fields against your client types and run your application tests.

See the [validation guide](/docs/guides/validation-and-errors), [health probes](/docs/guides/telemetry), and [full changelog](https://github.com/nagakotesh1994/velsu/blob/main/CHANGELOG.md).
