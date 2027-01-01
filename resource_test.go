package velsu_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nagakotesh1994/velsu"
	"github.com/nagakotesh1994/velsu/pkg/openapi"
)

type lookup struct {
	ID     uint8  `path:"id" json:"id" validate:"min=1"`
	Lang   string `query:"lang" json:"lang" validate:"omitempty,oneof=en fr"`
	Count  int16  `query:"count" json:"count"`
	Active bool   `query:"active" json:"active"`
}

func echoLookup(_ context.Context, in lookup) (lookup, error) { return in, nil }

func TestResourceParameters(t *testing.T) {
	app := velsu.New()
	api := app.Group("/api")
	show := velsu.Route(echoLookup, velsu.WithParams()).Tags("items")
	resource := velsu.Resource{Show: show.Summary("Read"), Destroy: show.Summary("Remove").Status(202)}
	resource.Register(api, "/items/")
	routes := app.Routes()
	if len(routes) != 2 || routes[0].Summary != "Read" || routes[1].Summary != "Remove" {
		t.Fatalf("actions: %+v", routes)
	}
	routes[0].Parameters[0].Name = "mutated"
	op := openapi.Build(app, openapi.Config{}).Paths["/api/items/{id}"]["get"]
	if op.RequestBody != nil || len(op.Parameters) != 4 || op.Parameters[0].Name != "id" || op.Parameters[0].Schema.Type != "integer" || op.Parameters[0].Schema.Minimum == nil || op.Parameters[1].In != "query" || len(op.Parameters[1].Schema.Enum) != 2 {
		t.Fatalf("schema: %+v", op)
	}
	for _, tc := range []struct {
		method, url string
		code        int
	}{
		{"GET", "/api/items/42?lang=fr&count=-2&active=true", 200}, {"DELETE", "/api/items/42", 202},
		{"GET", "/api/items/0", 422}, {"GET", "/api/items/256", 400}, {"GET", "/api/items/-1", 400},
		{"GET", "/api/items/1?lang=de", 422}, {"GET", "/api/items/1?lang=en&lang=en", 400},
		{"GET", "/api/items/1?lang=%ZZ", 400}, {"GET", "/api/items/1?active=maybe", 400},
		{"GET", "/api/items/1?count=32768", 400}, {"PUT", "/api/items/1", 405}, {"GET", "/api/items", 404},
	} {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest(tc.method, tc.url, strings.NewReader(`{"id":10}`)))
		if w.Code != tc.code {
			t.Errorf("%s %s: %d %s", tc.method, tc.url, w.Code, w.Body)
		}
		if tc.code == 200 && strings.TrimSpace(w.Body.String()) != `{"id":42,"lang":"fr","count":-2,"active":true}` {
			t.Errorf("got %s", w.Body)
		}
	}
}

func TestParamAuthorizationOrder(t *testing.T) {
	app := velsu.New()
	velsu.Get(app, "/items/{id}", echoLookup, velsu.WithParams(), velsu.WithAuthorizer(func(context.Context) error { return errors.New("denied") }))
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("GET", "/items/bad", nil))
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}

func TestResourceUpdate(t *testing.T) {
	type update struct {
		ID   int           `path:"id" validate:"min=1"`
		Body greetingInput `body:"json"`
	}
	app := velsu.New(velsu.WithMaxBodyBytes(48))
	change := func(_ context.Context, in update) (int, error) { return in.ID, nil }
	res := velsu.Resource{Update: velsu.Route(change, velsu.WithParams(), velsu.WithDisallowUnknownFields())}
	res.Register(app, "/items")
	op := openapi.Build(app, openapi.Config{}).Paths["/items/{id}"]["put"]
	if op.RequestBody == nil || len(op.Parameters) != 1 {
		t.Fatal("missing body or path schema")
	}
	for body, want := range map[string]int{
		`{"name":"Jo"}`: 200, `{"name":"Jo","ID":77}`: 400, `{"name":"J"}`: 422,
		"null": 400, "": 400, strings.Repeat(" ", 50) + "{}": 413,
	} {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest("PUT", "/items/42", strings.NewReader(body)))
		if w.Code != want || want == 200 && strings.TrimSpace(w.Body.String()) != "42" {
			t.Errorf("%q got %d %s", body, w.Code, w.Body)
		}
	}
}

func TestInvalidParamRegistration(t *testing.T) {
	for name, register := range map[string]func(*velsu.App){
		"missing path": func(a *velsu.App) { velsu.Get(a, "/items", echoLookup, velsu.WithParams()) },
		"tool": func(a *velsu.App) {
			velsu.Route(echoLookup, velsu.WithParams()).MCP("read", "Read").Register(a, "GET /items/{id}")
		},
		"untagged": func(a *velsu.App) { velsu.Post(a, "/items", (&greetingController{}).Greet, velsu.WithParams()) },
		"empty":    func(a *velsu.App) { velsu.Action{}.Register(a, "GET /items") },
		"strict without body": func(a *velsu.App) {
			velsu.Get(a, "/items/{id}", echoLookup, velsu.WithParams(), velsu.WithDisallowUnknownFields())
		},
		"resource empty path": func(a *velsu.App) {
			(velsu.Resource{}).Register(a, "")
		},
		"resource root slash": func(a *velsu.App) {
			(velsu.Resource{}).Register(a, "/")
		},
		"resource missing leading slash": func(a *velsu.App) {
			(velsu.Resource{}).Register(a, "items")
		},
	} {
		t.Run(name, func(t *testing.T) {
			app := velsu.New()
			defer func() {
				if recover() == nil || len(app.Routes()) != 0 {
					t.Fatal("expected registration failure")
				}
			}()
			register(app)
		})
	}
}

func TestActionImmutabilityOnBranch(t *testing.T) {
	base := velsu.Route(echoLookup, velsu.WithParams()).Tags("v1")
	a := base.Summary("Alpha").Status(200)
	b := base.Summary("Beta").Status(202)

	app := velsu.New()
	a.Register(app, "GET /a/{id}")
	b.Register(app, "GET /b/{id}")

	routes := app.Routes()
	if len(routes) != 2 {
		t.Fatalf("expected 2 routes, got %d", len(routes))
	}
	if routes[0].Summary != "Alpha" || routes[0].SuccessStatus != 200 {
		t.Fatalf("route A mutated: %+v", routes[0])
	}
	if routes[1].Summary != "Beta" || routes[1].SuccessStatus != 202 {
		t.Fatalf("route B mutated: %+v", routes[1])
	}
}
