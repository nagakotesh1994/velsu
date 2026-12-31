---
id: openapi
title: Auto OpenAPI 3.1 & /docs
---

`pkg/openapi` reflects over registered Velsu routes and Go structs to generate an **OpenAPI `3.1.0`** specification and serve a self-contained, zero-CDN interactive viewer.

## Registering OpenAPI Endpoints

```go
openapi.Register(app, openapi.Config{
	Title:          "Items API",
	Version:        "0.2.0",
	Description:    "Demonstrates typed handlers, RFC 9457 validation, and OpenAPI 3.1.",
	Servers:        []openapi.Server{{URL: "http://localhost:8080"}},
	SpecPath:       "/openapi.json", // default
	DocsPath:       "/docs",         // default
	DisableDocs:    os.Getenv("DISABLE_DOCS") == "true",
	IncludeUntyped: true,
})
```

## What the Generator Handles

- **OpenAPI 3.1 JSON Schema 2020-12:** primitives, `time.Time` (`date-time`), `[]byte` (`byte`), slices/arrays, maps (`additionalProperties`), nested structs, anonymous embedded structs (flattened), pointers (nullable `["string", "null"]` or `anyOf` with `$ref`—except `validate:"required"` pointers, which emit non-nullable schemas matching runtime rejection), `omitempty`, `additionalProperties: false` on request schemas when `WithDisallowUnknownFields()` is set (without mutating shared response component schemas), and `json:"-"` skipping.
- **Cycle guard & deduplication:** Named structs register a placeholder in `components/schemas` before recursing so self-referencing types emit valid `$ref` links without infinite loops. Colliding struct names across packages receive unique suffixes.
- **Validation tag reflection:** `required`, `min`/`max` (`minLength`/`maxLength`, `minItems`/`maxItems`, `minProperties`/`maxProperties` for maps, `minimum`/`maximum`), `oneof` (`enum`), `email` (`format: email`), and `url` (`format: uri`).
- **RFC 9457 `422` response:** Automatically documented on typed routes with non-empty request bodies.
- **Route freezing:** On the first request to `/openapi.json`, `Register` calls `base.Freeze()` before building and caching the spec so REST and OpenAPI stay in sync.
- **Safe docs HTML:** `DocsHandler` escapes `Title`, JSON-encodes `SpecPath`, and loads zero external CDN scripts—working completely offline.

## Standalone JSON Schema Reuse

`openapi.BuildStandaloneSchema(reflect.TypeOf(MyStruct{}))` generates a self-contained schema with referenced structs embedded under `"$defs"`. `pkg/mcp` uses this directly for MCP tool `inputSchema` definitions.
