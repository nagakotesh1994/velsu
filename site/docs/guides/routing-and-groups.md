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
