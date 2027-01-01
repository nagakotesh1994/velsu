package velsu_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/nagakotesh1994/velsu"
	"github.com/nagakotesh1994/velsu/pkg/mcp"
	"github.com/nagakotesh1994/velsu/pkg/openapi"
)

type greetingInput struct {
	Name string `json:"name" validate:"required,min=2"`
}

type greetingController struct{ prefix string }

func (c *greetingController) Greet(_ context.Context, in greetingInput) (string, error) {
	return c.prefix + in.Name, nil
}

func ExamplePost() {
	app := velsu.New()
	api := app.Group("/api")
	greetings := &greetingController{prefix: "Hello, "}
	velsu.Post(api, "/greet", greetings.Greet)

	req := httptest.NewRequest("POST", "/api/greet", strings.NewReader(`{"name":"Mira"}`))
	w := httptest.NewRecorder()
	app.ServeHTTP(w, req)
	fmt.Println(w.Code, strings.TrimSpace(w.Body.String()))
	// Output: 200 "Hello, Mira"
}

func ExampleGet() {
	app := velsu.New()
	status := func(context.Context, velsu.Empty) (string, error) { return "ok", nil }
	velsu.Get(app, "/status", status)
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("GET", "/status", nil))
	fmt.Println(w.Code, strings.TrimSpace(w.Body.String()))
	// Output: 200 "ok"
}

func TestTypedMethods(t *testing.T) {
	app := velsu.New()
	api := app.Group("/api").Group("/v1")
	c := &greetingController{prefix: "Hi "}
	empty := func(context.Context, velsu.Empty) (velsu.Empty, error) { return velsu.Empty{}, nil }
	velsu.Get(app, "/status", empty)
	velsu.Post(api, "/greet", c.Greet, velsu.WithStatus(201), velsu.WithDisallowUnknownFields())
	velsu.Put(api, "/greet", c.Greet)
	velsu.Patch(api, "/greet", c.Greet)
	velsu.Delete(api, "/greet", empty)
	const path = "/api/v1/greet"
	const valid = `{"name":"Jo"}`
	for _, tt := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/status", "", 204}, {"POST", path, valid, 201}, {"PUT", path, valid, 200}, {"PATCH", path, valid, 200}, {"DELETE", path, "", 204},
		{"GET", path, "", 405}, {"POST", path, `{"name":"J"}`, 422}, {"POST", path, `{"name":"Jo","extra":1}`, 400},
	} {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body)))
		if w.Code != tt.status || ((tt.status == 200 || tt.status == 201) && strings.TrimSpace(w.Body.String()) != `"Hi Jo"`) {
			t.Errorf("%s %s: got %d %s, want %d", tt.method, tt.path, w.Code, w.Body, tt.status)
		}
	}
	defer func() {
		if recover() == nil {
			t.Fatal("late registration should panic")
		}
	}()
	velsu.Get(app, "/late", empty)
}

func TestTypedRegistrationParity(t *testing.T) {
	c := &greetingController{}
	build := func(short bool) *velsu.App {
		app := velsu.New()
		api := app.Group("/api")
		api.Authorize(func(context.Context) error { return errors.New("denied") })
		opts := []velsu.HandlerOption{velsu.WithSummary("Greet a visitor"), velsu.WithOperationID("greet"), velsu.WithStatus(201), velsu.WithMCPTool("greet", "Greet a visitor")}
		if short {
			velsu.Post(api, "/hello", c.Greet, opts...)
		} else {
			velsu.Handle(api, "POST /hello", c.Greet, opts...)
		}
		return app
	}
	a, b := build(true), build(false)
	if !reflect.DeepEqual(openapi.Build(a, openapi.Config{}), openapi.Build(b, openapi.Config{})) {
		t.Fatal("OpenAPI metadata changed")
	}
	tools := mcp.ListTools(a)
	if len(tools) != 1 || tools[0].Name != "greet" || !reflect.DeepEqual(tools, mcp.ListTools(b)) {
		t.Fatal("tool metadata changed")
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, httptest.NewRequest("POST", "/api/hello", strings.NewReader("invalid")))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected authorization before decoding, got %d", w.Code)
	}
	if _, err := a.Routes()[0].MCPInvoker(t.Context(), json.RawMessage(`{"name":"Jo"}`)); err == nil {
		t.Fatal("MCP invocation should be denied")
	}
}

// BenchmarkTypedRoutes measures request dispatch after registration and warm-up.
func BenchmarkTypedRoutes(b *testing.B) {
	for _, method := range []string{"GET", "POST"} {
		for _, style := range []string{"Handle", "Helper"} {
			b.Run(method+"/"+style, func(b *testing.B) {
				app := velsu.New()
				api := app.Group("/api")
				c := &greetingController{prefix: "Hi "}
				get := func(context.Context, velsu.Empty) (string, error) { return "ok", nil }
				if method == "GET" {
					if style == "Handle" {
						velsu.Handle(api, "GET /hello", get)
					} else {
						velsu.Get(api, "/hello", get)
					}
				} else {
					if style == "Handle" {
						velsu.Handle(api, "POST /hello", c.Greet)
					} else {
						velsu.Post(api, "/hello", c.Greet)
					}
				}
				req := httptest.NewRequest(method, "/api/hello", nil)
				body := new(strings.Reader)
				reader := io.NopCloser(body)
				run := func() {
					if method == "POST" {
						body.Reset(`{"name":"Jo"}`)
						req.Body = reader
						req.ContentLength = int64(body.Len())
					}
					w := httptest.NewRecorder()
					app.ServeHTTP(w, req)
					if w.Code != 200 {
						b.Fatal(w.Code)
					}
				}
				run()
				b.ReportAllocs()
				for b.Loop() {
					run()
				}
			})
		}
	}
}
