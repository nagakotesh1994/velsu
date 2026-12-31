---
id: first-json-api
title: "01. First JSON API with Velsu"
---

## What You'll Build

A minimal, production-safe JSON API with `GET /healthz`, `GET /api/v1/items/{id}`, `POST /api/v1/items`, and graceful shutdown on `SIGINT`/`SIGTERM`.

## Prerequisites

- Go `1.24+` installed (`go version`).
- A new project initialized with `go get github.com/nagakotesh1994/velsu`.

## Complete Working Code

Create `main.go`:

```go
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/nagakotesh1994/velsu"
	"github.com/nagakotesh1994/velsu/pkg/response"
)

type Item struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type CreateItemRequest struct {
	Name string `json:"name" validate:"required,min=2,max=50"`
}

type HealthResponse struct {
	Status    string `json:"status"`
	Framework string `json:"framework"`
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	app := velsu.New(velsu.WithLogger(logger))

	velsu.Handle(app, "GET /healthz", func(ctx context.Context, _ velsu.Empty) (HealthResponse, error) {
		return HealthResponse{Status: "ok", Framework: "velsu"}, nil
	})

	var (
		mu    sync.RWMutex
		seq   int
		items = map[string]Item{}
	)

	api := app.Group("/api/v1")
	velsu.Handle(api, "POST /items", func(ctx context.Context, req CreateItemRequest) (Item, error) {
		mu.Lock()
		seq++
		id := fmt.Sprintf("item-%d", seq)
		item := Item{ID: id, Name: req.Name}
		items[id] = item
		mu.Unlock()
		return item, nil
	}, velsu.WithStatus(http.StatusCreated))

	api.Get("/items/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		mu.RLock()
		item, ok := items[id]
		mu.RUnlock()
		if !ok {
			if err := response.Error(w, http.StatusNotFound, "ITEM_NOT_FOUND", fmt.Sprintf("item %q not found", id)); err != nil {
				logger.ErrorContext(r.Context(), "write 404", slog.Any("error", err))
			}
			return
		}
		if err := response.JSON(w, http.StatusOK, item); err != nil {
			logger.ErrorContext(r.Context(), "write item", slog.Any("error", err))
		}
	})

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

In a second terminal:

```bash
curl -s http://localhost:8080/healthz
curl -i -X POST http://localhost:8080/api/v1/items \
  -H "Content-Type: application/json" \
  -d '{"name":"Shakti Vel"}'
curl -s http://localhost:8080/api/v1/items/item-1
curl -i http://localhost:8080/api/v1/items/missing
```

## Expected Output

```json
{"status":"ok","framework":"velsu"}
{"id":"item-1","name":"Shakti Vel"}
```

Missing item returns HTTP `404` with `Content-Type: application/problem+json; charset=utf-8`:

```json
{"title":"Not Found","status":404,"code":"ITEM_NOT_FOUND","detail":"item \"missing\" not found"}
```

## Common Mistakes / Troubleshooting

- **Registering routes after `app.Run` or `ServeHTTP`:** Velsu freezes the router on first serve—register all routes before calling `app.Run`.
- **Sending `null` or empty body to `POST /items`:** Non-`velsu.Empty` request types reject empty/null payloads with HTTP `400 INVALID_JSON`.
- **Windows PowerShell JSON quoting:** Use `curl.exe` (not the `Invoke-WebRequest` alias `curl`) and wrap JSON bodies in single quotes `'{"name":"Shakti Vel"}'`.
