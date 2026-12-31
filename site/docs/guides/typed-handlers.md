---
id: typed-handlers
title: Typed handlers
---

`velsu.Handle[Req, Res]` registers a strongly typed JSON handler on either `*velsu.App` or any route group (`*router.Router`).

## Catch misspelled fields

In the [quickstart](/docs/getting-started/quickstart), replace the existing registration with this one. Keep the same `greet` function.

```go title="main.go"
velsu.Handle(app, "POST /greet", greet,
    velsu.WithDisallowUnknownFields(),
    velsu.WithSummary("Greet a visitor"),
)
```

Restart the server and send this body to `POST /greet`.

```json
{"name": "Mira", "langauge": "en"}
```

By default Velsu ignores the extra key. With strict decoding, it triggers **400 INVALID_JSON**. Remove it and the request succeeds. A short name still produces **422 VALIDATION_ERROR**.

## Return 201 for a new item

Use the types and route group from the [items tutorial](/docs/tutorials/first-json-api). This simplified handler returns a fixed ID. The tutorial shows how to store the item.

```go
velsu.Handle(api, "POST /items", func(ctx context.Context, req CreateItemRequest) (Item, error) {
	return Item{ID: "1", Name: req.Name}, nil
},
	velsu.WithStatus(http.StatusCreated),
	velsu.WithSummary("Create an item"),
	velsu.WithDescription("Validates the payload and creates a new item."),
	velsu.WithTags("items"),
	velsu.WithOperationID("createItem"),
)
```

## All `HandlerOption` Helpers

| Option | Behavior |
| --- | --- |
| `WithStatus(code)` | Overrides success status (default: `200 OK`, or `204 No Content` when `Res` is `velsu.Empty`) |
| `WithDisallowUnknownFields()` | Rejects JSON payloads containing fields absent from `Req` (default is permissive) |
| `WithSkipValidation()` | Disables registration-time `CompileType` check and runtime `validate.Validate` |
| `WithSummary(s)` | Short summary for OpenAPI / MCP |
| `WithDescription(s)` | Detailed description for OpenAPI |
| `WithTags(tags...)` | Grouping tags for OpenAPI |
| `WithOperationID(id)` | Explicit OpenAPI `operationId` (also fallback MCP tool name) |
| `WithAuthorizer(fn...)` | Transport-independent `Authorizer` policies executed on both REST and MCP |
| `WithMCPTool(name, desc)` | Exposes the typed handler as an MCP tool on `POST /mcp` |
| `WithAllowPublicMCP()` | Explicitly opts an MCP-exposed route into public (no `Authorizer`) access when root HTTP middleware is registered |

## Built-In Request & Response Safeguards

1. **Supported request types:** Checked at registration time (`chan`, `func`, `complex`, `unsafe.Pointer` panic immediately).
2. **Body-size cap:** Enforced via `http.MaxBytesReader` (default `1 MiB`, configure with `velsu.WithMaxBodyBytes(n)`). Oversized bodies return HTTP `413 PAYLOAD_TOO_LARGE`.
3. **Single JSON value:** Trailing garbage or a second concatenated JSON value returns HTTP `400 INVALID_JSON`.
4. **Top-level `null`/nil rejection:** Empty bodies or literal JSON `null` (including whitespace-padded `null`) for **any** non-`Empty` `Req` type—structs, scalars, pointers, slices, or maps—return HTTP `400 INVALID_JSON` (matching MCP parity, while valid zero values like `0` still succeed).
5. **Encode-before-header safety:** Responses are encoded into a buffer **before** `WriteHeader`. If `json.Marshal` fails (e.g., `math.NaN()`), Velsu logs internally and returns sanitized RFC 9457 HTTP `500 INTERNAL_ERROR`—never `200 OK` with an empty body.
6. **Zero-body markers:** Use `velsu.Empty` for handlers with no request or response body.
