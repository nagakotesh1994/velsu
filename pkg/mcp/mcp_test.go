package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nagakotesh1994/velsu/pkg/middleware"
	"github.com/nagakotesh1994/velsu/pkg/response"
	"github.com/nagakotesh1994/velsu/pkg/router"
)

func TestMCPProtocolAndToolReuse(t *testing.T) {
	type CreateItemReq struct {
		Name     string `json:"name" validate:"required,min=2,max=40"`
		Category string `json:"category,omitempty" validate:"omitempty,oneof=tool relic"`
	}
	type ItemRes struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		RequestID string `json:"request_id,omitempty"`
	}

	r := router.New()
	r.Use(middleware.RequestID())

	// Register MCP BEFORE routes to verify lazy tool indexing.
	Register(r, Config{Name: "test-mcp", Version: "1.0.0"})

	api := r.Group("/api/v1")
	router.HandleTyped(api, "POST /items", func(ctx context.Context, req CreateItemReq) (ItemRes, error) {
		if req.Name == "boom" {
			return ItemRes{}, errors.New("secret internal failure")
		}
		return ItemRes{
			ID:        "item-1",
			Name:      req.Name,
			RequestID: middleware.RequestIDFromContext(ctx),
		}, nil
	},
		router.WithStatus(http.StatusCreated),
		router.WithSummary("Create an item"),
		router.WithMCPTool("create_item", "Validate and create a new item"),
	)

	// Opted-out route must NOT appear in tools/list.
	router.HandleTyped(api, "GET /hidden", func(ctx context.Context, _ router.Empty) (map[string]string, error) {
		return map[string]string{"ok": "true"}, nil
	})

	callRPC := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	t.Run("initialize", func(t *testing.T) {
		rec := callRPC(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("got status %d, want 200", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), ProtocolVersion) || !strings.Contains(rec.Body.String(), "test-mcp") {
			t.Fatalf("unexpected initialize response: %s", rec.Body.String())
		}
	})

	t.Run("notification returns 202 with empty body", func(t *testing.T) {
		rec := callRPC(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
		if rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
			t.Fatalf("got status=%d body=%q, want 202 empty", rec.Code, rec.Body.String())
		}
	})

	t.Run("ping", func(t *testing.T) {
		rec := callRPC(`{"jsonrpc":"2.0","id":2,"method":"ping"}`)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"result":{}`) {
			t.Fatalf("unexpected ping response: %s", rec.Body.String())
		}
	})

	t.Run("tools/list includes only opted-in tool with JSON Schema", func(t *testing.T) {
		rec := callRPC(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`)
		var resp struct {
			Result listToolsResult `json:"result"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if len(resp.Result.Tools) != 1 {
			t.Fatalf("got %d tools, want 1: %+v", len(resp.Result.Tools), resp.Result.Tools)
		}
		tool := resp.Result.Tools[0]
		if tool.Name != "create_item" || tool.Description != "Validate and create a new item" {
			t.Fatalf("unexpected tool: %+v", tool)
		}
		if tool.InputSchema.Properties["name"] == nil || tool.InputSchema.Properties["name"].MinLength == nil {
			t.Fatalf("expected validated name schema, got %+v", tool.InputSchema)
		}
	})

	t.Run("tools/call succeeds and propagates context", func(t *testing.T) {
		rec := callRPC(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"create_item","arguments":{"name":"Vel","category":"relic"}}}`)
		var resp struct {
			Result callToolResult `json:"result"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if resp.Result.IsError || len(resp.Result.Content) != 1 {
			t.Fatalf("unexpected tool result: %+v", resp.Result)
		}
		var item ItemRes
		if err := json.Unmarshal([]byte(resp.Result.Content[0].Text), &item); err != nil {
			t.Fatalf("unmarshal content: %v", err)
		}
		if item.ID != "item-1" || item.Name != "Vel" || item.RequestID == "" {
			t.Fatalf("unexpected item result: %+v", item)
		}
	})

	t.Run("tools/call reuses validation and returns Problem Details with isError=true", func(t *testing.T) {
		rec := callRPC(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"create_item","arguments":{"name":"x","category":"bad"}}}`)
		var resp struct {
			Result callToolResult `json:"result"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if !resp.Result.IsError {
			t.Fatalf("expected isError=true, got %+v", resp.Result)
		}
		var prob response.Problem
		if err := json.Unmarshal([]byte(resp.Result.Content[0].Text), &prob); err != nil {
			t.Fatalf("unmarshal problem: %v", err)
		}
		if prob.Status != http.StatusUnprocessableEntity || len(prob.Errors) != 2 {
			t.Fatalf("unexpected problem: %+v", prob)
		}
	})

	t.Run("tools/call sanitizes unexpected internal error", func(t *testing.T) {
		rec := callRPC(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"create_item","arguments":{"name":"boom"}}}`)
		if strings.Contains(rec.Body.String(), "secret") {
			t.Fatalf("internal error leaked in MCP response: %s", rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"isError":true`) {
			t.Fatalf("expected isError=true, got %s", rec.Body.String())
		}
	})

	t.Run("JSON-RPC error codes", func(t *testing.T) {
		tests := []struct {
			name     string
			body     string
			wantCode int
		}{
			{name: "parse error", body: `{bad`, wantCode: errCodeParseError},
			{name: "invalid request", body: `{"jsonrpc":"1.0","id":7,"method":"ping"}`, wantCode: errCodeInvalidRequest},
			{name: "method not found", body: `{"jsonrpc":"2.0","id":8,"method":"unknown"}`, wantCode: errCodeMethodNotFound},
			{name: "unknown tool", body: `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"nope"}}`, wantCode: errCodeInvalidParams},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				rec := callRPC(tc.body)
				var resp struct {
					Error *rpcError `json:"error"`
				}
				if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
					t.Fatalf("decode: %v", err)
				}
				if resp.Error == nil || resp.Error.Code != tc.wantCode {
					t.Fatalf("got error %+v, want code %d", resp.Error, tc.wantCode)
				}
			})
		}
	})
}

func TestMCPMutualRecursionToolSchema(t *testing.T) {
	type B struct {
		Name string `json:"name"`
	}
	type A struct {
		Title string `json:"title" validate:"required"`
		Next  *A     `json:"next,omitempty"`
		Child *B     `json:"child,omitempty"`
	}

	r := router.New()
	router.HandleTyped(r, "POST /nodes", func(ctx context.Context, req A) (router.Empty, error) {
		return router.Empty{}, nil
	}, router.WithMCPTool("", "Create node"), router.WithOperationID("createNode"))

	tools := ListTools(r)
	if len(tools) != 1 || tools[0].Name != "createNode" {
		t.Fatalf("unexpected tools: %+v", tools)
	}
	defs := tools[0].InputSchema.Defs
	if defs == nil || defs["A"] == nil || defs["B"] == nil {
		t.Fatalf("expected $defs to contain A (self-ref) and B, got %+v", defs)
	}
}
