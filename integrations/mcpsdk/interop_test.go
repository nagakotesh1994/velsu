package mcpsdk_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nagakotesh1994/velsu"
	velsumcp "github.com/nagakotesh1994/velsu/pkg/mcp"
)

type createItemReq struct {
	Name     string `json:"name" validate:"required,min=2,max=40"`
	Category string `json:"category,omitempty" validate:"omitempty,oneof=tool relic"`
}

type createItemRes struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func TestOfficialMCPSDKInterop(t *testing.T) {
	app := velsu.New()
	api := app.Group("/api/v1")

	velsu.Handle(api, "POST /items", func(ctx context.Context, req createItemReq) (createItemRes, error) {
		return createItemRes{ID: "item-1", Name: req.Name}, nil
	},
		velsu.WithStatus(http.StatusCreated),
		velsu.WithSummary("Create item"),
		velsu.WithMCPTool("create_item", "Validate and create an item"),
	)

	velsumcp.Register(app, velsumcp.Config{
		Name:    "velsu-interop",
		Version: "0.2.0",
	})

	ts := httptest.NewServer(app)
	defer ts.Close()

	ctx := context.Background()
	client := sdkmcp.NewClient(&sdkmcp.Implementation{
		Name:    "velsu-sdk-interop-client",
		Version: "1.0.0",
	}, nil)

	session, err := client.Connect(ctx, &sdkmcp.StreamableClientTransport{
		Endpoint:             ts.URL + velsumcp.DefaultPath,
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("SDK Connect failed: %v", err)
	}
	defer session.Close()

	toolsRes, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("SDK ListTools failed: %v", err)
	}
	if len(toolsRes.Tools) != 1 || toolsRes.Tools[0].Name != "create_item" {
		t.Fatalf("unexpected tools from SDK ListTools: %+v", toolsRes.Tools)
	}

	callRes, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: "create_item",
		Arguments: map[string]any{
			"name":     "Shakti Vel",
			"category": "relic",
		},
	})
	if err != nil {
		t.Fatalf("SDK CallTool failed: %v", err)
	}
	if callRes.IsError || len(callRes.Content) == 0 {
		t.Fatalf("unexpected CallTool result: %+v", callRes)
	}

	badRes, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
		Name: "create_item",
		Arguments: map[string]any{
			"name":     "x",
			"category": "bad",
		},
	})
	if err != nil {
		t.Fatalf("SDK CallTool (validation error) returned transport err: %v", err)
	}
	if !badRes.IsError {
		t.Fatalf("expected IsError=true on validation failure, got %+v", badRes)
	}
	textContent, ok := badRes.Content[0].(*sdkmcp.TextContent)
	if !ok || !strings.Contains(textContent.Text, "VALIDATION_ERROR") {
		t.Fatalf("expected RFC 9457 VALIDATION_ERROR in tool error content, got %+v", badRes.Content)
	}
}
