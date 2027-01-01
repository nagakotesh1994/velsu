---
id: typed-handlers
title: Typed handlers
---

Use `velsu.Get`, `velsu.Post`, `velsu.Put`, `velsu.Patch` or `velsu.Delete` to register a Go function on an app or a group. Pass only the path. Go infers the input and output types from the function.

## Organize routes with a controller

A controller is an ordinary Go struct. This one stores a greeting prefix and has two methods. The first takes no body. The second accepts a validated JSON object.

```go title="main.go"
package main

import (
    "context"
    "log"

    "github.com/nagakotesh1994/velsu"
)

type Greetings struct{ Prefix string }

type Input struct {
    Name string `json:"name" validate:"required,min=2"`
}

func (g Greetings) Index(ctx context.Context, _ velsu.Empty) (string, error) {
    return g.Prefix, nil
}

func (g Greetings) Create(ctx context.Context, in Input) (string, error) {
    return g.Prefix + ", " + in.Name + "!", nil
}

func main() {
    app := velsu.New()
    api := app.Group("/api")
    greetings := Greetings{Prefix: "Hello"}

    velsu.Get(api, "/greetings", greetings.Index)
    velsu.Post(api, "/greetings", greetings.Create)

    if err := app.Run(context.Background(), "127.0.0.1:8080"); err != nil {
        log.Fatal(err)
    }
}
```

Run `go run .` in an [initialized project](/docs/getting-started/installation). Open [GET /api/greetings](http://127.0.0.1:8080/api/greetings) to see `"Hello"`. Send `{"name":"Mira"}` to the same URL with POST and you get `"Hello, Mira!"`. A one-character name returns HTTP 422.

### Which helper should I use?

- **Typed JSON** — `velsu.Post(api, "/greetings", greetings.Create)` checks the JSON before calling your method. Use `velsu.Empty` for any method with no request body.
- **Path or query inputs** — use [typed parameters](/docs/guides/routing-and-groups#typed-path-and-query-inputs) with `velsu.WithParams()`, or use `api.Get` and `r.PathValue("id")` for direct HTTP access.
- **Explicit method pattern** — `velsu.Handle(api, "POST /greetings", greetings.Create)` remains equivalent to the POST helper. Register each route once.

## Catch misspelled fields

In the [quickstart](/docs/getting-started/quickstart), replace the existing registration with this one. Keep the same `greet` function.

```go title="main.go"
velsu.Post(app, "/greet", greet,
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
velsu.Post(api, "/items", func(ctx context.Context, req CreateItemRequest) (Item, error) {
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
| `WithParams()` | Reads explicitly tagged path, query and optional JSON body fields on HTTP routes |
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
