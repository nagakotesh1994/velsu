// Command basic demonstrates core Velsu features: routing, groups, composable
// middleware, generic typed handlers, automatic struct-tag validation (RFC 9457
// 422 responses), OpenAPI 3.1 generation (/openapi.json and toggleable /docs),
// MCP tool exposure (POST /mcp), SSE streaming (GET /api/v1/events), and
// graceful shutdown.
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
	"time"

	"github.com/nagakotesh1994/velsu"
	"github.com/nagakotesh1994/velsu/pkg/mcp"
	"github.com/nagakotesh1994/velsu/pkg/middleware"
	"github.com/nagakotesh1994/velsu/pkg/openapi"
	"github.com/nagakotesh1994/velsu/pkg/response"
)

type Item struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category,omitempty"`
	Contact  string `json:"contact,omitempty"`
}

type CreateItemRequest struct {
	Name     string `json:"name" validate:"required,min=2,max=50"`
	Category string `json:"category,omitempty" validate:"omitempty,oneof=tool weapon relic"`
	Contact  string `json:"contact,omitempty" validate:"omitempty,email"`
}

type HealthResponse struct {
	Status    string `json:"status"`
	Framework string `json:"framework"`
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	app := velsu.New(velsu.WithLogger(logger))
	app.Use(
		middleware.RequestID(),
		middleware.Logger(logger),
		middleware.Recover(logger),
		middleware.CORS(middleware.CORSConfig{
			AllowedOrigins: []string{"*"},
		}),
	)

	openapi.Register(app, openapi.Config{
		Title:          "Velsu Basic Example API",
		Version:        "0.3.0",
		Description:    "Demonstrates typed handlers, RFC 9457 validation, OpenAPI 3.1, MCP tools, and SSE streaming.",
		DisableDocs:    os.Getenv("DISABLE_DOCS") == "true",
		IncludeUntyped: true,
	})

	mcp.Register(app, mcp.Config{
		Name:    "velsu-basic-example",
		Version: "0.3.0",
	})

	velsu.Handle(app, "GET /healthz", func(ctx context.Context, _ velsu.Empty) (HealthResponse, error) {
		return HealthResponse{
			Status:    "ok",
			Framework: "velsu",
		}, nil
	},
		velsu.WithSummary("Health check"),
		velsu.WithTags("system"),
		velsu.WithOperationID("getHealth"),
	)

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
		item := Item{
			ID:       id,
			Name:     req.Name,
			Category: req.Category,
			Contact:  req.Contact,
		}
		items[id] = item
		mu.Unlock()
		return item, nil
	},
		velsu.WithStatus(http.StatusCreated),
		velsu.WithSummary("Create an item"),
		velsu.WithDescription("Validates the request payload and stores a new item in memory."),
		velsu.WithTags("items"),
		velsu.WithOperationID("createItem"),
		velsu.WithMCPTool("create_item", "Validate and create a new item"),
		// Demo endpoint intentionally opts into public MCP access alongside root HTTP middleware.
		velsu.WithAllowPublicMCP(),
	)

	api.Get("/items/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		mu.RLock()
		item, ok := items[id]
		mu.RUnlock()

		if !ok {
			if err := response.Error(w, http.StatusNotFound, "ITEM_NOT_FOUND", fmt.Sprintf("item %q not found", id)); err != nil {
				logger.ErrorContext(r.Context(), "failed to write not-found response", slog.Any("error", err))
			}
			return
		}
		if err := response.JSON(w, http.StatusOK, item); err != nil {
			logger.ErrorContext(r.Context(), "failed to write item response", slog.Any("error", err))
		}
	})

	api.Get("/events", func(w http.ResponseWriter, r *http.Request) {
		err := response.StreamSSE(r, w, func(ctx context.Context, sse *response.SSEWriter) error {
			for i := 1; i <= 3; i++ {
				select {
				case <-ctx.Done():
					return ctx.Err()
				default:
				}
				if err := sse.SendJSON("tick", map[string]any{
					"seq":       i,
					"framework": "velsu",
					"time":      time.Now().UTC().Format(time.RFC3339),
				}); err != nil {
					return err
				}
				if i < 3 {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(250 * time.Millisecond):
					}
				}
			}
			return sse.Send(response.SSEEvent{Event: "done", Data: "stream complete"})
		})
		if err != nil && r.Context().Err() == nil {
			logger.ErrorContext(r.Context(), "SSE stream error", slog.Any("error", err))
		}
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	addr := ":" + port

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	logger.Info("starting velsu basic example",
		slog.String("addr", addr),
		slog.Int("routes", len(app.Routes())),
		slog.String("openapi", openapi.DefaultSpecPath),
		slog.String("mcp", mcp.DefaultPath),
		slog.Bool("docs_enabled", os.Getenv("DISABLE_DOCS") != "true"),
	)
	if err := app.Run(ctx, addr); err != nil {
		logger.Error("server exited with error", slog.Any("error", err))
		os.Exit(1)
	}
	logger.Info("server stopped cleanly")
}
