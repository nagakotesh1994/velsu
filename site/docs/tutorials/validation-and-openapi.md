---
id: validation-and-openapi
title: "03. Validation & Auto OpenAPI 3.1"
---

## What You'll Build

A validated API with nested/slice/map structs, exact `int64` boundary validation, RFC 9457 `422` errors, live `GET /openapi.json`, and toggleable `GET /docs`.

## Prerequisites

- Completed [Tutorial 01](/docs/tutorials/first-json-api).

## Complete Working Code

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
	"github.com/nagakotesh1994/velsu/pkg/openapi"
)

type LineItem struct {
	SKU      string `json:"sku" validate:"required,min=2,max=20"`
	Quantity int64  `json:"quantity" validate:"required,min=1,max=1000"`
}

type CreateOrderReq struct {
	Email string     `json:"email" validate:"required,email"`
	Items []LineItem `json:"items" validate:"required,min=1"`
	Note  *string    `json:"note,omitempty" validate:"omitempty,max=200"`
}

type OrderRes struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	app := velsu.New(velsu.WithLogger(logger))

	openapi.Register(app, openapi.Config{
		Title:       "Orders API",
		Version:     "1.0.0",
		Description: "Validated orders service with OpenAPI 3.1.",
		DisableDocs: os.Getenv("DISABLE_DOCS") == "true",
	})

	api := app.Group("/api/v1")
	velsu.Handle(api, "POST /orders", func(ctx context.Context, req CreateOrderReq) (OrderRes, error) {
		return OrderRes{ID: "ord-1", Email: req.Email}, nil
	},
		velsu.WithStatus(http.StatusCreated),
		velsu.WithSummary("Create an order"),
		velsu.WithTags("orders"),
		velsu.WithDisallowUnknownFields(),
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx, ":8080"); err != nil {
		logger.Error("server failed", slog.Any("error", err))
		os.Exit(1)
	}
}
```

## Run & Test Commands

```bash
go run .
```

```bash
# Nested slice + email validation error (422 RFC 9457)
curl -i -X POST http://localhost:8080/api/v1/orders \
  -H "Content-Type: application/json" \
  -d '{"email":"not-an-email","items":[{"sku":"x","quantity":0}]}'

# Strict unknown field rejection (400)
curl -i -X POST http://localhost:8080/api/v1/orders \
  -H "Content-Type: application/json" \
  -d '{"email":"dev@velsu.dev","items":[{"sku":"AB1","quantity":1}],"unexpected":true}'

# OpenAPI 3.1 document
curl -s http://localhost:8080/openapi.json
```

Open `http://localhost:8080/docs` to view the generated docs UI (run with `DISABLE_DOCS=true` to verify `/docs` returns `404` while `/openapi.json` stays `200`).

## Expected Output

The invalid payload returns HTTP `422` with per-field errors for `email`, `items[0].sku`, and `items[0].quantity`.

## Common Mistakes / Troubleshooting

- **Incompatible validation tags (e.g., `email` on `int` or `min=1.5` on `int64`):** Velsu panics at registration time via `validate.CompileType` instead of silently ignoring broken tags.
- **Disabling docs in production:** Set `DisableDocs: os.Getenv("APP_ENV") == "production"` or toggle via `DISABLE_DOCS=true`.
