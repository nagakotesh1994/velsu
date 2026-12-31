---
id: quickstart
title: Quickstart
---

Build and run a complete Velsu server with health check, typed JSON creation, validation, OpenAPI 3.1, and graceful shutdown.

## 1. Write `main.go`

```go
package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/nagakotesh1994/velsu"
	"github.com/nagakotesh1994/velsu/pkg/middleware"
	"github.com/nagakotesh1994/velsu/pkg/openapi"
)

type HealthRes struct {
	Status    string `json:"status"`
	Framework string `json:"framework"`
}

type CreateItemReq struct {
	Name     string `json:"name" validate:"required,min=2,max=50"`
	Category string `json:"category,omitempty" validate:"omitempty,oneof=tool weapon relic"`
}

type ItemRes struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category,omitempty"`
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	app := velsu.New(velsu.WithLogger(logger))
	app.Use(
		middleware.RequestID(),
		middleware.Logger(logger),
		middleware.Recover(logger),
		middleware.CORS(middleware.CORSConfig{
			AllowedOrigins: []string{"http://localhost:3000"},
		}),
	)

	openapi.Register(app, openapi.Config{
		Title:       "Quickstart API",
		Version:     "0.1.0",
		DisableDocs: os.Getenv("DISABLE_DOCS") == "true",
	})

	velsu.Handle(app, "GET /healthz", func(ctx context.Context, _ velsu.Empty) (HealthRes, error) {
		return HealthRes{Status: "ok", Framework: "velsu"}, nil
	}, velsu.WithSummary("Health check"))

	api := app.Group("/api/v1")
	velsu.Handle(api, "POST /items", func(ctx context.Context, req CreateItemReq) (ItemRes, error) {
		return ItemRes{ID: "item-1", Name: req.Name, Category: req.Category}, nil
	},
		velsu.WithStatus(http.StatusCreated),
		velsu.WithSummary("Create an item"),
		velsu.WithTags("items"),
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := app.Run(ctx, ":8080"); err != nil {
		logger.Error("server exited with error", slog.Any("error", err))
		os.Exit(1)
	}
}
```

## 2. Run the Server

```bash
go run .
```

## 3. Smoke-Test the Endpoints

import Tabs from '@theme/Tabs';
import TabItem from '@theme/TabItem';

<Tabs>
  <TabItem value="bash" label="bash">

```bash
# Health check
curl -i http://localhost:8080/healthz

# Valid create (201 Created)
curl -i -X POST http://localhost:8080/api/v1/items \
  -H "Content-Type: application/json" \
  -d '{"name":"Shakti Vel","category":"relic"}'

# Validation failure (422 application/problem+json)
curl -i -X POST http://localhost:8080/api/v1/items \
  -H "Content-Type: application/json" \
  -d '{"name":"x","category":"invalid"}'

# OpenAPI 3.1 JSON and interactive docs
curl -s http://localhost:8080/openapi.json | head -n 30
```

  </TabItem>
  <TabItem value="ps" label="PowerShell">

```powershell
curl.exe -i http://localhost:8080/healthz

curl.exe -i -X POST http://localhost:8080/api/v1/items `
  -H "Content-Type: application/json" `
  -d '{"name":"Shakti Vel","category":"relic"}'

curl.exe -i -X POST http://localhost:8080/api/v1/items `
  -H "Content-Type: application/json" `
  -d '{"name":"x","category":"invalid"}'

curl.exe -s http://localhost:8080/openapi.json
```

  </TabItem>
</Tabs>

Open `http://localhost:8080/docs` in your browser to browse the offline, zero-CDN interactive docs viewer.

## What's Next

- Walk through [Architecture](/docs/getting-started/architecture) to understand Velsu's core vs. integration boundary.
- Start [Tutorial 01: First JSON API](/docs/tutorials/first-json-api).
