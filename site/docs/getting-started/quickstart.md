---
id: quickstart
title: Build your first API
sidebar_label: Quickstart
---

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

Create a local `POST /greet` endpoint, try two requests and inspect the OpenAPI schema generated from your Go types. You need Go 1.26 or newer.

## 1. Create a project

Run these commands in a terminal. If you followed [Installation](/docs/getting-started/installation), use your existing project and skip to step 2.

```bash
mkdir greetings
cd greetings
go mod init example.com/greetings
go get github.com/nagakotesh1994/velsu
```

## 2. Add the handler

Save this complete program as `main.go`. The highlighted lines define the input rule and connect the function to its HTTP route.

```go title="main.go" {12,25}
package main

import (
    "context"
    "log"

    "github.com/nagakotesh1994/velsu"
    "github.com/nagakotesh1994/velsu/pkg/openapi"
)

type Input struct {
    Name string `json:"name" validate:"required,min=2"`
}

type Reply struct {
    Message string `json:"message"`
}

func greet(ctx context.Context, in Input) (Reply, error) {
    return Reply{Message: "Hello, " + in.Name + "!"}, nil
}

func main() {
    app := velsu.New()
    velsu.Handle(app, "POST /greet", greet)
    openapi.Register(app, openapi.Config{
        Title: "Greetings API", Version: "1.0.0",
    })

    if err := app.Run(context.Background(), "127.0.0.1:8080"); err != nil {
        log.Fatal(err)
    }
}
```

- **Input** maps the JSON key `name` to a Go string. The name must contain at least two characters.
- **Handler** receives validated input. Return a `Reply` and a nil error for HTTP 200.
- **Registration** tells Velsu which method and path call the handler. Register all routes before starting the server.

## 3. Start the server

```bash
go run .
```

Leave this terminal running. Open [the generated API docs](http://127.0.0.1:8080/docs) in a browser. You should see **Greetings API** and the `POST /greet` route.

## 4. Try both requests

Open a second terminal. The first request succeeds. The second sends a one-character name so you can see how validation works.

<Tabs groupId="shell">
<TabItem value="bash" label="Bash">

```bash title="Valid name"
curl -i http://127.0.0.1:8080/greet \
  -H 'Content-Type: application/json' \
  -d '{"name":"Mira"}'
```

```bash title="Short name"
curl -i http://127.0.0.1:8080/greet \
  -H 'Content-Type: application/json' \
  -d '{"name":"M"}'
```

</TabItem>
<TabItem value="ps" label="PowerShell">

```powershell title="Valid name"
'{"name":"Mira"}' | curl.exe -i http://127.0.0.1:8080/greet -H "Content-Type: application/json" --data-binary "@-"
```

```powershell title="Short name"
'{"name":"M"}' | curl.exe -i http://127.0.0.1:8080/greet -H "Content-Type: application/json" --data-binary "@-"
```

</TabItem>
</Tabs>

```json title="200 OK"
{"message":"Hello, Mira!"}
```

For the short name, expect **HTTP 422**. Look at `errors[0].field` to find the input to fix and `errors[0].rule` to see which check failed.

## 5. Change a rule

Change `min=2` to `min=5`, stop the first terminal with **Ctrl+C**, and run `go run .` again. The same request for Mira now returns 422. Open [the JSON schema](http://127.0.0.1:8080/openapi.json) and search for `minLength`. It now reads `5`.

## Where to go next

- [Build an items API](/docs/tutorials/first-json-api) with path parameters and graceful shutdown.
- [Add health probes and metrics](/docs/guides/telemetry) before deploying.
- [Test a handler without opening a port](/docs/tutorials/testing-and-benchmarks).
