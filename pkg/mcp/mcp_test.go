package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nagakotesh1994/velsu/pkg/middleware"
	"github.com/nagakotesh1994/velsu/pkg/response"
	"github.com/nagakotesh1994/velsu/pkg/router"
	"github.com/nagakotesh1994/velsu/pkg/telemetry"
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
		router.WithAllowPublicMCP(),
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

func TestMCPUnifiedAuthOriginAndStrictParsing(t *testing.T) {
	type secretReq struct {
		Name string `json:"name" validate:"required"`
	}
	type secretRes struct {
		OK bool `json:"ok"`
	}

	var invoked int
	r := router.New()
	denyPolicy := func(ctx context.Context) error {
		return response.NewProblemError(http.StatusForbidden, "FORBIDDEN", "role admin required")
	}

	Register(r, Config{
		Name:           "secure-mcp",
		Version:        "1.0.0",
		AllowedOrigins: []string{"https://trusted.example.com"},
	})

	admin := r.Group("/admin")
	admin.Authorize(denyPolicy)
	router.HandleTyped(admin, "POST /secret", func(ctx context.Context, req secretReq) (secretRes, error) {
		invoked++
		return secretRes{OK: true}, nil
	}, router.WithMCPTool("admin_secret", "Restricted admin tool"))

	t.Run("protected REST returns 403 and MCP tool call is denied without invoking handler", func(t *testing.T) {
		restRec := httptest.NewRecorder()
		restReq := httptest.NewRequest(http.MethodPost, "/admin/secret", strings.NewReader(`{"name":"x"}`))
		r.ServeHTTP(restRec, restReq)
		if restRec.Code != http.StatusForbidden {
			t.Fatalf("REST got status %d, want 403", restRec.Code)
		}

		mcpRec := httptest.NewRecorder()
		mcpReq := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"admin_secret","arguments":{"name":"x"}}}`))
		mcpReq.Header.Set("Origin", "https://trusted.example.com")
		r.ServeHTTP(mcpRec, mcpReq)
		if mcpRec.Code != http.StatusOK || !strings.Contains(mcpRec.Body.String(), `"isError":true`) || !strings.Contains(mcpRec.Body.String(), "FORBIDDEN") {
			t.Fatalf("MCP expected denied tool result, got status=%d body=%s", mcpRec.Code, mcpRec.Body.String())
		}
		if invoked != 0 {
			t.Fatalf("expected handler never to be invoked, got %d", invoked)
		}
	})

	t.Run("untrusted origin rejected with 403", func(t *testing.T) {
		for _, origin := range []string{"https://evil.example.com", "https://trusted.example.com/extra", "*"} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
			req.Header.Set("Origin", origin)
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("origin %q: got status %d, want 403", origin, rec.Code)
			}
		}
	})

	t.Run("trailing JSON and batch arrays rejected", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}{"extra":true}`))
		r.ServeHTTP(rec, req)
		if !strings.Contains(rec.Body.String(), `-32700`) {
			t.Fatalf("expected parse error for trailing JSON, got %s", rec.Body.String())
		}

		batchRec := httptest.NewRecorder()
		batchReq := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`))
		batchReq.Header.Set(HeaderProtocolVersion, ProtocolVersion20260728)
		r.ServeHTTP(batchRec, batchReq)
		if !strings.Contains(batchRec.Body.String(), `-32600`) {
			t.Fatalf("expected invalid request for batch array in 2026-07-28 stateless mode, got %s", batchRec.Body.String())
		}
	})

	t.Run("late route registration after MCP request panics due to freeze", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic on late route registration after MCP request froze router")
			}
		}()
		router.HandleTyped(r, "POST /late", func(ctx context.Context, _ router.Empty) (router.Empty, error) {
			return router.Empty{}, nil
		}, router.WithMCPTool("late_tool", "late"))
	})
}

func TestMCPTransportAuthenticatorAndToolAuthorizer(t *testing.T) {
	r := router.New()
	Register(r, Config{
		Name:    "auth-mcp",
		Version: "1.0.0",
		Authenticator: func(req *http.Request) (context.Context, error) {
			if req.Header.Get("Authorization") != "Bearer valid-token" {
				return nil, errors.New("missing or bad token")
			}
			return req.Context(), nil
		},
		ToolAuthorizer: func(ctx context.Context, toolName string) error {
			if toolName == "blocked_tool" {
				return errors.New("denied")
			}
			return nil
		},
	})

	var called int
	router.HandleTyped(r, "POST /blocked", func(ctx context.Context, _ router.Empty) (router.Empty, error) {
		called++
		return router.Empty{}, nil
	}, router.WithMCPTool("blocked_tool", "Blocked tool"))
	router.HandleTyped(r, "POST /allowed", func(ctx context.Context, _ router.Empty) (map[string]bool, error) {
		return map[string]bool{"ok": true}, nil
	}, router.WithMCPTool("allowed_tool", "Allowed tool"))

	if err := ValidateTools(r); err != nil {
		t.Fatalf("ValidateTools: %v", err)
	}

	// Unauthenticated request -> 401.
	unauthRec := httptest.NewRecorder()
	r.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`)))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated got status %d, want 401", unauthRec.Code)
	}

	// Authenticated call to blocked_tool -> denied, handler never called.
	blockedReq := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"blocked_tool"}}`))
	blockedReq.Header.Set("Authorization", "Bearer valid-token")
	blockedRec := httptest.NewRecorder()
	r.ServeHTTP(blockedRec, blockedReq)
	if !strings.Contains(blockedRec.Body.String(), `"isError":true`) || called != 0 {
		t.Fatalf("expected blocked_tool denied with called=0, got called=%d body=%s", called, blockedRec.Body.String())
	}

	// Authenticated call to allowed_tool -> succeeds.
	allowedReq := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"allowed_tool"}}`))
	allowedReq.Header.Set("Authorization", "Bearer valid-token")
	allowedRec := httptest.NewRecorder()
	r.ServeHTTP(allowedRec, allowedReq)
	if !strings.Contains(allowedRec.Body.String(), `"isError":false`) {
		t.Fatalf("expected allowed_tool success, got %s", allowedRec.Body.String())
	}
}

func TestMCPExactIDValidationAndLargeIntegers(t *testing.T) {
	r := router.New()
	Register(r, Config{Name: "id-test", Version: "1.0.0"})

	tests := []struct {
		name      string
		body      string
		wantIDRaw string
		wantErr   int
	}{
		{
			name:      "large integer beyond float64 exact precision preserved",
			body:      `{"jsonrpc":"2.0","id":9007199254740993,"method":"ping"}`,
			wantIDRaw: `9007199254740993`,
		},
		{
			name:      "max int64 preserved",
			body:      `{"jsonrpc":"2.0","id":9223372036854775807,"method":"ping"}`,
			wantIDRaw: `9223372036854775807`,
		},
		{
			name:      "string id preserved",
			body:      `{"jsonrpc":"2.0","id":"req-99","method":"ping"}`,
			wantIDRaw: `"req-99"`,
		},
		{
			name:      "explicit null id returns response",
			body:      `{"jsonrpc":"2.0","id":null,"method":"ping"}`,
			wantIDRaw: `null`,
		},
		{
			name:    "object id rejected with -32600",
			body:    `{"jsonrpc":"2.0","id":{"bad":1},"method":"ping"}`,
			wantErr: errCodeInvalidRequest,
		},
		{
			name:    "array id rejected with -32600",
			body:    `{"jsonrpc":"2.0","id":[1,2],"method":"ping"}`,
			wantErr: errCodeInvalidRequest,
		},
		{
			name:    "boolean id rejected with -32600",
			body:    `{"jsonrpc":"2.0","id":true,"method":"ping"}`,
			wantErr: errCodeInvalidRequest,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(tc.body)))
			var resp rpcResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("unmarshal %q: %v", rec.Body.String(), err)
			}
			if tc.wantErr != 0 {
				if resp.Error == nil || resp.Error.Code != tc.wantErr {
					t.Fatalf("got error %+v, want %d", resp.Error, tc.wantErr)
				}
				return
			}
			if string(resp.ID) != tc.wantIDRaw {
				t.Fatalf("got id %s, want exact %s", string(resp.ID), tc.wantIDRaw)
			}
		})
	}
}

func TestMCP2025BatchArrays(t *testing.T) {
	r := router.New()
	Register(r, Config{Name: "batch-test", Version: "1.0.0", MaxBatchSize: 2})

	t.Run("mixed batch returns only non-notification responses", func(t *testing.T) {
		body := `[{"jsonrpc":"2.0","id":9007199254740993,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/initialized"}]`
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("got status %d, want 200", rec.Code)
		}
		var out []rpcResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("unmarshal batch response %q: %v", rec.Body.String(), err)
		}
		if len(out) != 1 || string(out[0].ID) != "9007199254740993" {
			t.Fatalf("unexpected batch output: %s", rec.Body.String())
		}
	})

	t.Run("all-notification batch returns 202 empty body", func(t *testing.T) {
		body := `[{"jsonrpc":"2.0","method":"notifications/initialized"}]`
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(body)))
		if rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
			t.Fatalf("got status=%d body=%q, want 202 empty", rec.Code, rec.Body.String())
		}
	})

	t.Run("empty batch rejected with -32600", func(t *testing.T) {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`[]`)))
		if !strings.Contains(rec.Body.String(), `-32600`) {
			t.Fatalf("expected -32600, got %s", rec.Body.String())
		}
	})

	t.Run("oversized batch rejected with -32600", func(t *testing.T) {
		body := `[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","id":2,"method":"ping"},{"jsonrpc":"2.0","id":3,"method":"ping"}]`
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(body)))
		if !strings.Contains(rec.Body.String(), `-32600`) {
			t.Fatalf("expected -32600 for batch exceeding MaxBatchSize, got %s", rec.Body.String())
		}
	})
}

func TestMCPCancellation(t *testing.T) {
	type principalKey struct{}
	r := router.New()
	started := make(chan struct{})
	canceled := make(chan struct{})

	router.HandleTyped(r, "POST /slow", func(ctx context.Context, _ router.Empty) (map[string]string, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		return nil, ctx.Err()
	}, router.WithMCPTool("slow_tool", "Waits until canceled"))

	Register(r, Config{
		Name:    "cancel-test",
		Version: "1.0.0",
		Authenticator: func(req *http.Request) (context.Context, error) {
			return context.WithValue(req.Context(), principalKey{}, "verified-user-1"), nil
		},
		CancelScope: func(ctx context.Context) string {
			p, _ := ctx.Value(principalKey{}).(string)
			return p
		},
	})

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":9007199254740993,"method":"tools/call","params":{"name":"slow_tool"}}`)))
		done <- rec
	}()

	<-started

	cancelRec := httptest.NewRecorder()
	r.ServeHTTP(cancelRec, httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":9007199254740993,"reason":"user aborted"}}`)))
	if cancelRec.Code != http.StatusAccepted {
		t.Fatalf("cancel notification got status %d, want 202", cancelRec.Code)
	}

	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight MCP tool was not canceled by notifications/cancelled")
	}

	rec := <-done
	if !strings.Contains(rec.Body.String(), `"isError":true`) {
		t.Fatalf("expected canceled tool result isError=true, got %s", rec.Body.String())
	}
}

func TestMCPCancellationIsolatedAcrossCallers(t *testing.T) {
	type principalKey struct{}
	r := router.New()
	started := make(chan struct{})
	release := make(chan struct{})
	var wasCanceled bool

	router.HandleTyped(r, "POST /job", func(ctx context.Context, _ router.Empty) (map[string]string, error) {
		close(started)
		select {
		case <-ctx.Done():
			wasCanceled = true
			return nil, ctx.Err()
		case <-release:
			return map[string]string{"done": "yes"}, nil
		}
	}, router.WithMCPTool("job_tool", "Caller-isolated job"))

	Register(r, Config{
		Name:    "iso-cancel",
		Version: "1.0.0",
		Authenticator: func(req *http.Request) (context.Context, error) {
			switch req.Header.Get("Authorization") {
			case "Bearer user-A":
				return context.WithValue(req.Context(), principalKey{}, "user-A"), nil
			case "Bearer user-B":
				return context.WithValue(req.Context(), principalKey{}, "user-B"), nil
			default:
				return nil, errors.New("unauthorized")
			}
		},
		CancelScope: func(ctx context.Context) string {
			p, _ := ctx.Value(principalKey{}).(string)
			return p
		},
	})

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"job_tool"}}`))
		req.Header.Set("Authorization", "Bearer user-A")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		done <- rec
	}()

	<-started

	// User B attempts to cancel request id=1 belonging to User A.
	attackerReq := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":1}}`))
	attackerReq.Header.Set("Authorization", "Bearer user-B")
	attackerRec := httptest.NewRecorder()
	r.ServeHTTP(attackerRec, attackerReq)
	if attackerRec.Code != http.StatusAccepted {
		t.Fatalf("got status %d, want 202", attackerRec.Code)
	}

	close(release)
	rec := <-done
	if wasCanceled || !strings.Contains(rec.Body.String(), `"isError":false`) {
		t.Fatalf("User B must not cancel User A's request; wasCanceled=%v body=%s", wasCanceled, rec.Body.String())
	}
}

func TestMCP20260728StatelessRevision(t *testing.T) {
	type echoReq struct {
		Text string `json:"text" validate:"required"`
	}
	type echoRes struct {
		Text string `json:"text"`
	}

	r := router.New()
	router.HandleTyped(r, "POST /echo", func(ctx context.Context, req echoReq) (echoRes, error) {
		return echoRes{Text: req.Text}, nil
	}, router.WithMCPTool("echo", "Echoes text"))
	Register(r, Config{Name: "stateless-mcp", Version: "2.0.0"})

	t.Run("server/discover returns 2026-07-28 metadata without session id", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"server/discover"}`))
		req.Header.Set(HeaderMethod, "server/discover")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("got status %d, want 200", rec.Code)
		}
		if rec.Header().Get("Mcp-Session-Id") != "" {
			t.Fatal("stateless 2026-07-28 must not emit Mcp-Session-Id")
		}
		body := rec.Body.String()
		for _, want := range []string{ProtocolVersion20260728, `"supportedProtocolVersions"`, `"_meta"`} {
			if !strings.Contains(body, want) {
				t.Fatalf("discover response missing %q: %s", want, body)
			}
		}
	})

	t.Run("initialize and ping rejected in 2026-07-28", func(t *testing.T) {
		for _, method := range []string{"initialize", "ping"} {
			req := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"`+method+`","params":{"_meta":{"protocolVersion":"2026-07-28"}}}`))
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if !strings.Contains(rec.Body.String(), `-32601`) {
				t.Fatalf("%s in 2026-07-28 expected -32601, got %s", method, rec.Body.String())
			}
		}
	})

	t.Run("Mcp-Method and Mcp-Name mismatch rejected", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`))
		req.Header.Set(HeaderMethod, "tools/call")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if !strings.Contains(rec.Body.String(), `-32600`) {
			t.Fatalf("expected -32600 on Mcp-Method mismatch, got %s", rec.Body.String())
		}

		req2 := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hi"}}}`))
		req2.Header.Set(HeaderName, "other")
		rec2 := httptest.NewRecorder()
		r.ServeHTTP(rec2, req2)
		if !strings.Contains(rec2.Body.String(), `-32600`) {
			t.Fatalf("expected -32600 on Mcp-Name mismatch, got %s", rec2.Body.String())
		}
	})

	t.Run("tools/call includes resultType in 2026-07-28", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"echo","arguments":{"text":"vel"},"_meta":{"protocolVersion":"2026-07-28"}}}`))
		req.Header.Set(HeaderProtocolVersion, ProtocolVersion20260728)
		req.Header.Set(HeaderMethod, "tools/call")
		req.Header.Set(HeaderName, "echo")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if !strings.Contains(rec.Body.String(), `"resultType":"tool_result"`) {
			t.Fatalf("expected resultType=tool_result, got %s", rec.Body.String())
		}
	})
}

func TestRESTAndMCPSharedAuthorization(t *testing.T) {
	// SEC-01 regression: path-based root middleware protecting /orders must NOT
	// be silently bypassed when the route is exposed over /mcp.
	type orderReq struct {
		Item string `json:"item" validate:"required"`
	}
	type orderRes struct {
		OrderID string `json:"order_id"`
	}
	type roleKey struct{}

	pathAuthMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if strings.HasPrefix(req.URL.Path, "/orders") && req.Header.Get("X-Role") != "buyer" {
				_ = response.Error(w, http.StatusForbidden, "FORBIDDEN", "buyer role required")
				return
			}
			next.ServeHTTP(w, req)
		})
	}

	t.Run("root middleware before MCP route without Authorizer or AllowPublicMCP fails closed", func(t *testing.T) {
		r := router.New()
		r.Use(pathAuthMW)
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic when exposing MCP tool under root middleware without Authorizer or WithAllowPublicMCP")
			}
		}()
		router.HandleTyped(r, "POST /orders", func(ctx context.Context, req orderReq) (orderRes, error) {
			return orderRes{OrderID: "ord-1"}, nil
		}, router.WithMCPTool("create_order", "Create an order"))
	})

	t.Run("root middleware attached after MCP route without Authorizer or AllowPublicMCP fails closed", func(t *testing.T) {
		r := router.New()
		router.HandleTyped(r, "POST /orders", func(ctx context.Context, req orderReq) (orderRes, error) {
			return orderRes{OrderID: "ord-1"}, nil
		}, router.WithMCPTool("create_order", "Create an order"))
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic when attaching root middleware after unprotected MCP tool registration")
			}
		}()
		r.Use(pathAuthMW)
	})

	t.Run("shared Authorizer denies both REST and MCP then allows authorized principal, explicit public works", func(t *testing.T) {
		var calls int
		r := router.New()
		r.Use(pathAuthMW)
		// Attach verified role from header into context for both REST and MCP.
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				ctx := context.WithValue(req.Context(), roleKey{}, req.Header.Get("X-Role"))
				next.ServeHTTP(w, req.WithContext(ctx))
			})
		})

		Register(r, Config{Name: "sec01-test", Version: "1.0.0"})

		orders := r.Group("/orders")
		orders.Authorize(func(ctx context.Context) error {
			role, _ := ctx.Value(roleKey{}).(string)
			if role != "buyer" {
				return response.NewProblemError(http.StatusForbidden, "FORBIDDEN", "buyer role required")
			}
			return nil
		})
		router.HandleTyped(orders, "POST /", func(ctx context.Context, req orderReq) (orderRes, error) {
			calls++
			return orderRes{OrderID: "ord-1"}, nil
		}, router.WithMCPTool("create_order", "Create an order"))

		router.HandleTyped(r, "GET /public-info", func(ctx context.Context, _ router.Empty) (map[string]string, error) {
			return map[string]string{"status": "public"}, nil
		}, router.WithMCPTool("public_info", "Public info"), router.WithAllowPublicMCP())

		// Denied on both REST and MCP — handler must never run.
		restDeny := httptest.NewRecorder()
		r.ServeHTTP(restDeny, httptest.NewRequest(http.MethodPost, "/orders/", strings.NewReader(`{"item":"book"}`)))
		if restDeny.Code != http.StatusForbidden {
			t.Fatalf("REST deny got status %d, want 403", restDeny.Code)
		}

		mcpDeny := httptest.NewRecorder()
		r.ServeHTTP(mcpDeny, httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"create_order","arguments":{"item":"book"}}}`)))
		if mcpDeny.Code != http.StatusOK || !strings.Contains(mcpDeny.Body.String(), `"isError":true`) || !strings.Contains(mcpDeny.Body.String(), "FORBIDDEN") {
			t.Fatalf("MCP deny unexpected response: status=%d body=%s", mcpDeny.Code, mcpDeny.Body.String())
		}
		if calls != 0 {
			t.Fatalf("denied requests must never invoke handler, got calls=%d", calls)
		}

		// Authorized principal succeeds on both REST and MCP.
		restOKReq := httptest.NewRequest(http.MethodPost, "/orders/", strings.NewReader(`{"item":"book"}`))
		restOKReq.Header.Set("X-Role", "buyer")
		restOK := httptest.NewRecorder()
		r.ServeHTTP(restOK, restOKReq)
		if restOK.Code != http.StatusOK {
			t.Fatalf("REST authorized got status %d, want 200 (body=%s)", restOK.Code, restOK.Body.String())
		}

		mcpOKReq := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"create_order","arguments":{"item":"book"}}}`))
		mcpOKReq.Header.Set("X-Role", "buyer")
		mcpOK := httptest.NewRecorder()
		r.ServeHTTP(mcpOK, mcpOKReq)
		if !strings.Contains(mcpOK.Body.String(), `"isError":false`) || calls != 2 {
			t.Fatalf("MCP authorized unexpected response: calls=%d body=%s", calls, mcpOK.Body.String())
		}

		// Explicit public tool succeeds without role.
		pubRec := httptest.NewRecorder()
		r.ServeHTTP(pubRec, httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"public_info"}}`)))
		if !strings.Contains(pubRec.Body.String(), `"isError":false`) || !strings.Contains(pubRec.Body.String(), "public") {
			t.Fatalf("public tool unexpected response: %s", pubRec.Body.String())
		}
	})
}

func TestAnonymousCancellationIsolated(t *testing.T) {
	// SEC-02 regression: two anonymous callers (no CancelScope / unauthenticated)
	// must NOT be able to cancel each other's in-flight requests via notifications/cancelled.
	r := router.New()
	started := make(chan struct{})
	release := make(chan struct{})
	canceled := make(chan struct{}, 1)

	router.HandleTyped(r, "POST /anon-job", func(ctx context.Context, _ router.Empty) (map[string]string, error) {
		close(started)
		select {
		case <-ctx.Done():
			canceled <- struct{}{}
			return nil, ctx.Err()
		case <-release:
			return map[string]string{"done": "yes"}, nil
		}
	}, router.WithMCPTool("anon_job", "Anonymous job"))

	Register(r, Config{Name: "sec02-anon", Version: "1.0.0"})

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":42,"method":"tools/call","params":{"name":"anon_job"}}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		done <- rec
	}()

	<-started

	// Second anonymous caller (even forging arbitrary Authorization / Mcp-Session-Id headers)
	// sends notifications/cancelled for id 42.
	cancelReq := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":42}}`))
	cancelRec := httptest.NewRecorder()
	r.ServeHTTP(cancelRec, cancelReq)

	time.Sleep(50 * time.Millisecond)
	close(release)
	rec := <-done

	select {
	case <-canceled:
		t.Fatalf("SEC-02 bypass: anonymous caller canceled another anonymous caller's request (body=%s)", rec.Body.String())
	default:
	}
	if !strings.Contains(rec.Body.String(), `"isError":false`) {
		t.Fatalf("expected anonymous request to succeed, got %s", rec.Body.String())
	}
}

func TestAuthenticatedCallerCancellationIsolated(t *testing.T) {
	// SEC-02 regression: unverified raw Authorization header must NOT be hashed
	// as cancel scope when no CancelScope is wired to verified authentication.
	type principalKey struct{}
	r := router.New()
	started := make(chan struct{})
	release := make(chan struct{})
	canceled := make(chan struct{}, 1)

	router.HandleTyped(r, "POST /auth-job", func(ctx context.Context, _ router.Empty) (map[string]string, error) {
		close(started)
		select {
		case <-ctx.Done():
			canceled <- struct{}{}
			return nil, ctx.Err()
		case <-release:
			return map[string]string{"done": "yes"}, nil
		}
	}, router.WithMCPTool("auth_job", "Auth job"))

	Register(r, Config{
		Name:    "sec02-auth",
		Version: "1.0.0",
		Authenticator: func(req *http.Request) (context.Context, error) {
			switch req.Header.Get("X-Test-User") {
			case "alice":
				return context.WithValue(req.Context(), principalKey{}, "alice"), nil
			case "bob":
				return context.WithValue(req.Context(), principalKey{}, "bob"), nil
			default:
				return nil, response.NewProblemError(http.StatusUnauthorized, "UNAUTHORIZED", "bad user")
			}
		},
		CancelScope: func(ctx context.Context) string {
			p, _ := ctx.Value(principalKey{}).(string)
			return p
		},
	})

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"auth_job"}}`))
		req.Header.Set("X-Test-User", "alice")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		done <- rec
	}()

	<-started

	// Bob tries to cancel Alice's request with the exact same ID (7).
	bobCancel := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":7}}`))
	bobCancel.Header.Set("X-Test-User", "bob")
	r.ServeHTTP(httptest.NewRecorder(), bobCancel)

	time.Sleep(50 * time.Millisecond)
	close(release)
	rec := <-done

	select {
	case <-canceled:
		t.Fatalf("SEC-02 bypass: Bob canceled Alice's request (body=%s)", rec.Body.String())
	default:
	}
	if !strings.Contains(rec.Body.String(), `"isError":false`) {
		t.Fatalf("expected Alice's request to succeed, got %s", rec.Body.String())
	}
}

func TestDuplicateActiveMCPID(t *testing.T) {
	// SEC-02 regression: duplicate active IDs within the same scope must be
	// rejected instead of silently overwriting, and old cleanup must never
	// delete a newer active entry sharing the same ID.
	type principalKey struct{}
	r := router.New()
	started := make(chan struct{})
	release := make(chan struct{})

	router.HandleTyped(r, "POST /dup-job", func(ctx context.Context, _ router.Empty) (map[string]string, error) {
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
			return map[string]string{"done": "yes"}, nil
		}
	}, router.WithMCPTool("dup_job", "Dup job"))

	Register(r, Config{
		Name:    "sec02-dup",
		Version: "1.0.0",
		Authenticator: func(req *http.Request) (context.Context, error) {
			return context.WithValue(req.Context(), principalKey{}, "alice"), nil
		},
		CancelScope: func(ctx context.Context) string {
			p, _ := ctx.Value(principalKey{}).(string)
			return p
		},
	})

	done1 := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		req := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":99,"method":"tools/call","params":{"name":"dup_job"}}`))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		done1 <- rec
	}()

	<-started

	// Second concurrent request with the SAME verified scope and request ID 99 must fail cleanly.
	dupDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		dupRec := httptest.NewRecorder()
		r.ServeHTTP(dupRec, httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":99,"method":"tools/call","params":{"name":"dup_job"}}`)))
		dupDone <- dupRec
	}()

	var dupRec *httptest.ResponseRecorder
	select {
	case dupRec = <-dupDone:
	case <-time.After(200 * time.Millisecond):
		close(release)
		<-done1
		<-dupDone
		t.Fatal("SEC-02 bypass: duplicate active ID was not rejected and entered handler")
	}
	if !strings.Contains(dupRec.Body.String(), `"error"`) || !strings.Contains(dupRec.Body.String(), "-32600") {
		close(release)
		<-done1
		t.Fatalf("expected duplicate active ID to be rejected with -32600, got %s", dupRec.Body.String())
	}

	close(release)
	rec1 := <-done1
	if !strings.Contains(rec1.Body.String(), `"isError":false`) {
		t.Fatalf("expected first request to succeed cleanly, got %s", rec1.Body.String())
	}

	// Direct registry check: stale cleanup from an earlier generation must never
	// delete a newer active entry reusing the same (scope, id) after expiry.
	reg := newCancellationRegistry()
	now := time.Now()
	reg.now = func() time.Time { return now }
	reg.ttl = 10 * time.Millisecond

	_, cleanupOld, err := reg.track(context.Background(), "alice", json.RawMessage(`99`))
	if err != nil {
		t.Fatalf("track old: %v", err)
	}
	now = now.Add(20 * time.Millisecond)
	_, cleanupNew, err := reg.track(context.Background(), "alice", json.RawMessage(`99`))
	if err != nil {
		t.Fatalf("track new after expiry: %v", err)
	}
	cleanupOld()
	if reg.len() != 1 {
		t.Fatalf("old generation cleanup deleted newer active entry; len=%d", reg.len())
	}
	cleanupNew()
	if reg.len() != 0 {
		t.Fatalf("expected registry empty after new cleanup; len=%d", reg.len())
	}
}

func TestVersionConflictRejected(t *testing.T) {
	// SEC-04: contradictory HTTP header and _meta.protocolVersion must be rejected.
	r := router.New()
	Register(r, Config{Name: "sec04-test", Version: "1.0.0"})

	req := httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"protocolVersion":"2026-07-28"}}}`))
	req.Header.Set(HeaderProtocolVersion, ProtocolVersion20250326)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), `-32602`) || !strings.Contains(rec.Body.String(), "conflicting protocol versions") {
		t.Fatalf("expected -32602 conflicting protocol versions error, got %s", rec.Body.String())
	}
}

func TestMCPObjectInputSchema(t *testing.T) {
	// SEC-05: non-object request types exposed as MCP tools must advertise an
	// object inputSchema and wrap/unwrap {"value": ...} consistently.
	r := router.New()
	router.HandleTyped(r, "POST /double", func(ctx context.Context, n int) (int, error) {
		return n * 2, nil
	}, router.WithMCPTool("double_int", "Doubles an integer"))
	Register(r, Config{Name: "sec05-test", Version: "1.0.0"})

	tools := ListTools(r)
	if len(tools) != 1 || tools[0].InputSchema.Type != "object" {
		t.Fatalf("expected object inputSchema wrapper, got %+v", tools)
	}
	valSchema := tools[0].InputSchema.Properties["value"]
	if valSchema == nil || valSchema.Type != "integer" {
		t.Fatalf("expected properties.value integer schema, got %+v", tools[0].InputSchema)
	}

	okRec := httptest.NewRecorder()
	r.ServeHTTP(okRec, httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"double_int","arguments":{"value":21}}}`)))
	if !strings.Contains(okRec.Body.String(), `"isError":false`) || !strings.Contains(okRec.Body.String(), "42") {
		t.Fatalf("expected wrapped call to return 42, got %s", okRec.Body.String())
	}

	badRec := httptest.NewRecorder()
	r.ServeHTTP(badRec, httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"double_int","arguments":21}}`)))
	if !strings.Contains(badRec.Body.String(), `"isError":true`) {
		t.Fatalf("expected unwrapped primitive call to fail, got %s", badRec.Body.String())
	}
}

func TestTelemetryMCPApplicationFailure(t *testing.T) {
	// OBS-04: MCP returning HTTP 200 with isError:true or JSON-RPC error must be
	// tracked accurately as application-layer failures separate from HTTP 2xx.
	type reqT struct {
		Mode string `json:"mode" validate:"required,oneof=ok fail"`
	}
	collector := telemetry.New()
	r := router.New()
	r.Use(collector.Middleware())

	router.HandleTyped(r, "POST /op", func(ctx context.Context, req reqT) (map[string]string, error) {
		if req.Mode == "fail" {
			return nil, errors.New("boom")
		}
		return map[string]string{"ok": "yes"}, nil
	}, router.WithMCPTool("do_op", "Do operation"), router.WithAllowPublicMCP())

	Register(r, Config{
		Name:     "obs04-test",
		Version:  "1.0.0",
		Observer: collector,
		ToolAuthorizer: func(ctx context.Context, toolName string) error {
			if toolName == "denied_op" {
				return errors.New("nope")
			}
			return nil
		},
	})
	router.HandleTyped(r, "POST /denied", func(ctx context.Context, _ router.Empty) (router.Empty, error) {
		return router.Empty{}, nil
	}, router.WithMCPTool("denied_op", "Denied operation"), router.WithAllowPublicMCP())

	calls := []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"do_op","arguments":{"mode":"ok"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"do_op","arguments":{"mode":"invalid"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"do_op","arguments":{"mode":"fail"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"denied_op"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"attacker_random_9999"}}`,
	}
	for _, body := range calls {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("expected HTTP 200 transport status, got %d body=%s", rec.Code, rec.Body.String())
		}
	}

	snap := collector.Snapshot()
	if snap.TotalRequests != 5 || snap.TotalErrors != 0 {
		t.Fatalf("expected HTTP layer 5 requests / 0 5xx errors, got %+v", snap)
	}
	if snap.MCPInFlight != 0 || snap.MCPTotalCalls != 5 || snap.MCPTotalErrors != 4 {
		t.Fatalf("OBS-04 regression: expected MCP 5 calls / 4 errors / 0 in-flight, got %+v", snap)
	}
	gotOutcomes := map[string]uint64{}
	for _, tm := range snap.MCPByTool {
		gotOutcomes[tm.Tool+":"+tm.Outcome] = tm.Calls
	}
	for _, want := range []string{"do_op:ok", "do_op:invalid", "do_op:internal", "denied_op:denied", "unknown:unknown_tool"} {
		if gotOutcomes[want] != 1 {
			t.Fatalf("expected %s=1, got %+v", want, gotOutcomes)
		}
	}
}

func TestMCPPanicRecordedAsInternalOutcome(t *testing.T) {
	// R-04: if an MCP tool handler panics, the observer must record "internal"
	// (never "ok") while letting the panic propagate identically to Recover.
	collector := telemetry.New()
	r := router.New()
	r.Use(middleware.Recover(nil))
	router.HandleTyped(r, "POST /panic", func(ctx context.Context, _ router.Empty) (router.Empty, error) {
		panic("unexpected tool crash")
	}, router.WithMCPTool("panic_tool", "Panics"), router.WithAllowPublicMCP())
	Register(r, Config{
		Name:     "r04-test",
		Version:  "1.0.0",
		Observer: collector,
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, DefaultPath, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"panic_tool"}}`)))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 from Recover, got %d", rec.Code)
	}
	snap := collector.Snapshot()
	if snap.MCPInFlight != 0 || snap.MCPTotalCalls != 1 || snap.MCPTotalErrors != 1 {
		t.Fatalf("R-04 regression: expected 1 MCP call / 1 error / 0 in-flight, got %+v", snap)
	}
	if len(snap.MCPByTool) != 1 || snap.MCPByTool[0].Outcome != "internal" {
		t.Fatalf("R-04 regression: expected outcome=internal on panic, got %+v", snap.MCPByTool)
	}
}
