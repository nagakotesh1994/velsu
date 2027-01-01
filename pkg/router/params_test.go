package router

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestBindParamsSecurityEdgeCases(t *testing.T) {
	type queryReq struct {
		ID     int64  `path:"id" validate:"min=1"`
		Lang   string `query:"lang"`
		Active bool   `query:"active"`
		Limit  uint8  `query:"limit"`
	}
	plan, bodyIdx := compileParams(reflect.TypeOf(queryReq{}), "/items/{id}")
	if bodyIdx != -1 {
		t.Fatalf("expected no body field, got %d", bodyIdx)
	}

	tests := []struct {
		name    string
		target  string
		pathID  string
		wantErr bool
	}{
		{name: "valid path only skips query parse", target: "/items/42", pathID: "42"},
		{name: "valid path and query", target: "/items/42?lang=te&active=true&limit=255", pathID: "42"},
		{name: "strict bool rejects 1", target: "/items/1?active=1", pathID: "1", wantErr: true},
		{name: "strict bool rejects TRUE", target: "/items/1?active=TRUE", pathID: "1", wantErr: true},
		{name: "uint8 overflow rejected", target: "/items/1?limit=256", pathID: "1", wantErr: true},
		{name: "duplicate query param rejected", target: "/items/1?lang=en&lang=te", pathID: "1", wantErr: true},
		{name: "malformed percent encoding rejected", target: "/items/1?lang=%ZZ", pathID: "1", wantErr: true},
		{name: "oversized query string rejected", target: "/items/1?lang=" + strings.Repeat("a", maxRawQueryBytes+1), pathID: "1", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			req.SetPathValue("id", tc.pathID)
			var dst queryReq
			err := bindParams(req, &dst, plan)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for %s, got nil (dst=%+v)", tc.name, dst)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error for %s: %v", tc.name, err)
			}
		})
	}
}

func TestCompileParamsPanicsOnInvalidDefinitions(t *testing.T) {
	type unexportedTagged struct {
		secret string `path:"secret"`
	}
	type dupQuery struct {
		A string `query:"q"`
		B string `query:"q"`
	}
	type unsupportedType struct {
		Tags []string `query:"tags"`
	}
	type doubleBody struct {
		A struct{ X string } `body:"json"`
		B struct{ Y string } `body:"json"`
	}
	type noParams struct {
		Body struct{ X string } `body:"json"`
	}

	cases := map[string]struct {
		typ  reflect.Type
		path string
	}{
		"non-struct":         {typ: reflect.TypeOf("bad"), path: "/x"},
		"unexported tagged":  {typ: reflect.TypeOf(unexportedTagged{}), path: "/{secret}"},
		"duplicate query":    {typ: reflect.TypeOf(dupQuery{}), path: "/x"},
		"unsupported slice":  {typ: reflect.TypeOf(unsupportedType{}), path: "/x"},
		"double body":        {typ: reflect.TypeOf(doubleBody{}), path: "/x"},
		"body without param": {typ: reflect.TypeOf(noParams{}), path: "/x"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("expected panic for %s", name)
				}
			}()
			compileParams(tc.typ, tc.path)
		})
	}
}

func TestMixedJSONRequestsInParallel(t *testing.T) {
	type payload struct {
		Name string `json:"name" validate:"required"`
	}
	app := New()
	echo := func(_ context.Context, p payload) (payload, error) { return p, nil }
	HandleTyped(app, "POST /normal", echo)
	HandleTyped(app, "POST /strict", echo, WithDisallowUnknownFields())
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			for j := range 30 {
				name := fmt.Sprintf("request-%d-%d", i, j)
				if j == 0 {
					name += strings.Repeat("a", maxPooledBufferCap)
				}
				body := `{"name":"` + name + `"}`
				path := "/normal"
				if j%2 == 0 {
					path = "/strict"
				}
				w := httptest.NewRecorder()
				app.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(body)))
				if w.Code != http.StatusOK || w.Body.String() != body+"\n" {
					t.Errorf("unexpected response for request %d-%d: HTTP %d, %d bytes", i, j, w.Code, w.Body.Len())
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestMixedRegistrationIsSerialized(t *testing.T) {
	for range 50 {
		r := New()
		result := make(chan any, 2)
		attempt := func(register func()) {
			defer func() { result <- recover() }()
			register()
		}
		go attempt(func() { r.Use(func(h http.Handler) http.Handler { return h }) })
		go attempt(func() {
			HandleTyped(r, "GET /demo", func(context.Context, Empty) (Empty, error) {
				return Empty{}, nil
			}, WithMCPTool("demo", "Demo"))
		})
		a, b := <-result, <-result
		if (a == nil) == (b == nil) || r.HasRootMiddleware() == (len(r.Routes()) != 0) {
			t.Fatalf("expected exactly one registration to succeed, got %v and %v", a, b)
		}
	}
}

func FuzzDecodeJSONReaderStrict(f *testing.F) {
	f.Add([]byte(`{"name":"vel"}`))
	f.Add([]byte(`null`))
	f.Add([]byte(``))
	f.Add([]byte(`{"name":"a"}{"name":"b"}`))
	f.Add([]byte(`{"name":"a","extra":1}`))
	f.Add([]byte(`{bad`))

	type payload struct {
		Name string `json:"name"`
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		var a, b payload
		normal := decodeJSONReader(bytes.NewReader(data), false, &a)
		strict := decodeJSONReader(bytes.NewReader(data), true, &b)
		if strict == nil && (normal != nil || a != b) {
			t.Fatal("strict and normal decoding disagree on an accepted payload")
		}
		if normal == nil && (!json.Valid(bytes.TrimSpace(data)) || bytes.Equal(bytes.TrimSpace(data), []byte("null"))) {
			t.Fatal("accepted invalid or null JSON")
		}
	})
}

func FuzzBindParams(f *testing.F) {
	f.Add("42", "lang=en&active=true")
	f.Add("abc", "lang=%ZZ")
	f.Add("-9223372036854775809", "active=maybe")
	f.Add("1", "lang=a&lang=b")

	type reqType struct {
		ID     int64  `path:"id"`
		Lang   string `query:"lang"`
		Active bool   `query:"active"`
	}
	plan, _ := compileParams(reflect.TypeOf(reqType{}), "/items/{id}")

	f.Fuzz(func(t *testing.T, pathID, rawQuery string) {
		if len(rawQuery) > maxRawQueryBytes+64 {
			return
		}
		req := &http.Request{Method: http.MethodGet, URL: httptest.NewRequest(http.MethodGet, "/", nil).URL}
		req.URL.RawQuery = rawQuery
		req.SetPathValue("id", pathID)
		var dst reqType
		_ = bindParams(req, &dst, plan)
	})
}
