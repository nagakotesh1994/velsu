---
id: routing-and-groups
title: Routing
description: Register a Go handler, read a path parameter, group routes and apply a shared policy.
---

## Basic routing

A route connects an HTTP method and a path to a Go function. To respond to a browser request, use `app.Get`. It accepts the same handler signature as Go’s `net/http` package.

```go
app.Get("/hello", func(w http.ResponseWriter, r *http.Request) {
    fmt.Fprintln(w, "Hello from Velsu!")
})
```

Add this inside `main`, after creating the app and before calling `app.Run`. Import `fmt` and `net/http`. Visit [localhost:8080/hello](http://127.0.0.1:8080/hello) to see the greeting.

<details>
<summary>Show the complete server</summary>

```go title="main.go"
package main

import (
    "context"
    "fmt"
    "log"
    "net/http"

    "github.com/nagakotesh1994/velsu"
)

func main() {
    app := velsu.New()

    app.Get("/hello", func(w http.ResponseWriter, r *http.Request) {
        fmt.Fprintln(w, "Hello from Velsu!")
    })

    if err := app.Run(context.Background(), "127.0.0.1:8080"); err != nil {
        log.Fatal(err)
    }
}
```

After [installing Velsu](/docs/getting-started/installation), save this file and run `go run .`.

</details>

### Choosing a method

For the most common JSON routes, pass a named function or a [controller method](/docs/guides/typed-handlers) directly.

```go
api := app.Group("/api")
velsu.Get(api, "/greetings", greetings.Index)
velsu.Post(api, "/greetings", greetings.Create)
```

Use `Get`, `Post`, `Put`, `Patch` or `Delete` when you need the HTTP request and response writer. For JSON endpoints that need decoding and validation, use a [typed handler](/docs/guides/typed-handlers).

If a library already gives you an `http.Handler`, pass it to `app.Handle` with the method and path in one string. For example, you can mount the standard library’s static file server.

```go
files := http.FileServer(http.Dir("./public"))
app.Handle("GET /assets/", http.StripPrefix("/assets/", files))
```

A request for `/assets/logo.svg` reads `./public/logo.svg`. Keep only public files in that directory.

## Route parameters

To greet a different person on each request, put a name in braces in the path. Read it with `r.PathValue` using the same name.

```go
app.Get("/hello/{name}", func(w http.ResponseWriter, r *http.Request) {
    w.Header().Set("Content-Type", "text/plain; charset=utf-8")
    fmt.Fprintf(w, "Hello, %s!", r.PathValue("name"))
})
```

Restart the server, then open [localhost:8080/hello/Mira](http://127.0.0.1:8080/hello/Mira). The response is `Hello, Mira!`. Changing the last segment to `Dev` gives you `Hello, Dev!` without registering another route.

### Query parameters

For a value that is optional, use the query string. In the same handler, read `?lang=es` with `r.URL.Query().Get("lang")`. If the key is absent, Go returns an empty string.

## Typed path and query inputs

Add `velsu.WithParams()` to read parameters into a flat request struct. Without this option, typed routes keep their existing JSON behavior.

```go title="main.go"
package main

import (
    "context"
    "log"

    "github.com/nagakotesh1994/velsu"
)

type Lookup struct {
    ID   int64  `path:"id" json:"id" validate:"min=1"`
    Lang string `query:"lang" json:"lang" validate:"omitempty,oneof=en fr"`
}

func show(ctx context.Context, in Lookup) (Lookup, error) {
    return in, nil
}

func main() {
    app := velsu.New()
    velsu.Get(app, "/items/{id}", show, velsu.WithParams())
    if err := app.Run(context.Background(), "127.0.0.1:8080"); err != nil {
        log.Fatal(err)
    }
}
```

Run this as a separate program. Visit [the example item](http://127.0.0.1:8080/items/42?lang=fr) to get `{"id":42,"lang":"fr"}`. Try changing the ID to `abc` for HTTP 400 or `0` for HTTP 422.

- Use strings, signed or unsigned integers, or booleans (`true` and `false`). Missing query fields keep their Go zero value. Duplicate values for a declared query field return HTTP 400.
- If you declare a `query` field, Velsu checks the entire encoded query string after `?` before parsing it. Requests over 16 KiB (16,384 bytes) return HTTP 400. Path-only bindings skip this check.
- Each exported field needs one source. Use `json` tags to name fields in validation errors. If you omit the JSON tag, errors use the Go field name.
- An optional struct field tagged `body:"json"` receives the entire JSON object. When present, the body is required. Without this field the handler ignores the body.
- HTTP parameters are unavailable to MCP tools. Combining `WithParams()` with `WithMCPTool` fails at registration.

## Resource routes

To group controller actions, replace the `velsu.Get` line in the example above with the following block. Only the actions you supply are registered.

```go
items := velsu.Resource{
    Show: velsu.Route(show, velsu.WithParams()).
        Summary("Find an item").
        Tags("Items"),
}
items.Register(app, "/items")
```

`Index` and `Store` use GET and POST on the collection. `Show`, `Update`, `Patch` and `Destroy` use GET, PUT, PATCH and DELETE on `/items/{id}`. Use `WithParams()` to receive the ID. To handle an update, add a separate body field to the request.

```go
type Changes struct {
    Name string `json:"name" validate:"required,min=2"`
}

type UpdateItem struct {
    ID   int64   `path:"id" json:"id" validate:"min=1"`
    Body Changes `body:"json"`
}
```

Send `{"name":"Hammer"}` to `PUT /items/42`. The handler receives `in.ID == 42` and `in.Body.Name == "Hammer"`. Use `velsu.Route(update, velsu.WithParams(), velsu.WithDisallowUnknownFields())` for the `Update` action to reject extra JSON fields.

### Configure a single action

For one route you can configure the action and register it directly. The final `Register` call installs it. Choose one registration style for each route.

```go
velsu.Route(show, velsu.WithParams()).
    Summary("Find an item").
    Tags("Items").
    Register(app, "GET /items/{id}")
```

## Route groups

Suppose every endpoint in your API starts with `/api/v1`. Declare that prefix once on the group. Each route adds its own path.

```go
api := app.Group("/api/v1")

api.Get("/items/{id}", func(w http.ResponseWriter, r *http.Request) {
    w.Header().Set("Content-Type", "text/plain; charset=utf-8")
    fmt.Fprintf(w, "Item %s", r.PathValue("id"))
})
```

A request to `GET /api/v1/items/42` returns `Item 42`. The unprefixed path `/items/42` remains unregistered.

### Group middleware

Call `Use` before adding routes to a group. Each route keeps the middleware in place when you register it. A sibling group keeps its own middleware.

```go
admin := api.Group("/admin")
admin.Use(middleware.RequestID())
```

Import `github.com/nagakotesh1994/velsu/pkg/middleware`. Routes you add to `admin` now include a [request ID](/docs/guides/middleware). A request ID is for tracing and does not grant access.

## Shared authorization

When a typed route is also an MCP tool, use `Authorize` to check access on both transports. In this example, your authentication layer supplies `roleFromContext` from a verified identity.

```go
protected := api.Group("/reports")
protected.Authorize(func(ctx context.Context) error {
    if roleFromContext(ctx) != "admin" {
        return response.NewProblemError(
            http.StatusForbidden, "FORBIDDEN", "admin role required",
        )
    }
    return nil
})
```

Register protected handlers on `protected`. A plain error from an authorizer becomes HTTP 403. Import `github.com/nagakotesh1994/velsu/pkg/response` to customize the error.

:::warning Exposing a route as an MCP tool
Group HTTP middleware cannot run on MCP calls. Velsu rejects tool registration on a group with raw HTTP middleware. If you use root HTTP middleware, give each tool an authorizer or explicitly choose `WithAllowPublicMCP()` for a public tool. See [MCP configuration](/docs/guides/mcp).
:::

## Inspecting routes

Use `app.Routes()` to get a copy of the registered routes. Velsu freezes the router when serving begins or when it first builds the OpenAPI or MCP route index. Register all routes and middleware before that point. Use `app.IsFrozen()` to check the state. Later registrations panic.
