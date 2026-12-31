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
	r := router.New()
	started := make(chan struct{})
	canceled := make(chan struct{})

	router.HandleTyped(r, "POST /slow", func(ctx context.Context, _ router.Empty) (map[string]string, error) {
		close(started)
		<-ctx.Done()
		close(canceled)
		return nil, ctx.Err()
	}, router.WithMCPTool("slow_tool", "Waits until canceled"))

	Register(r, Config{Name: "cancel-test", Version: "1.0.0"})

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

	Register(r, Config{Name: "iso-cancel", Version: "1.0.0"})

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
