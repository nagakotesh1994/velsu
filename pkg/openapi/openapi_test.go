package openapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nagakotesh1994/velsu/pkg/router"
)

func TestNumericAndMapConstraints(t *testing.T) {
	type input struct {
		Price  float64           `validate:"min=.5,max=+2"`
		ID     uint64            `validate:"oneof=18446744073709551615"`
		Labels map[string]string `validate:"min=1,max=3"`
	}
	s := BuildStandaloneSchema(reflect.TypeFor[input]())
	for name, want := range map[string][]string{
		"Price":  {`"minimum":0.5`, `"maximum":2`},
		"ID":     {`"enum":[18446744073709551615]`},
		"Labels": {`"minProperties":1`, `"maxProperties":3`},
	} {
		b, err := json.Marshal(s.Properties[name])
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, part := range want {
			if !strings.Contains(string(b), part) {
				t.Errorf("%s: missing %s in %s", name, part, b)
			}
		}
	}
}

func TestSchemaGenerationComplexTypesAndCycles(t *testing.T) {
	type Embedded struct {
		ID string `json:"id" validate:"required"`
	}
	type Address struct {
		City string `json:"city" validate:"required,min=2,max=64"`
		Zip  string `json:"zip,omitempty"`
	}
	type RecursiveNode struct {
		Label string         `json:"label" validate:"required"`
		Next  *RecursiveNode `json:"next,omitempty"`
	}
	type CreateOrderReq struct {
		Embedded
		Email     string         `json:"email" validate:"required,email"`
		Homepage  string         `json:"homepage,omitempty" validate:"omitempty,url"`
		Status    string         `json:"status" validate:"oneof=draft active"`
		Quantity  int            `json:"quantity" validate:"min=1,max=10"`
		Tags      []string       `json:"tags,omitempty" validate:"omitempty,min=1,max=5"`
		Address   Address        `json:"address"`
		Note      *string        `json:"note,omitempty"`
		Meta      map[string]any `json:"meta,omitempty"`
		CreatedAt time.Time      `json:"created_at"`
		Raw       []byte         `json:"raw,omitempty"`
		Tree      *RecursiveNode `json:"tree,omitempty"`
		Secret    string         `json:"-"`
	}

	gen := newSchemaGenerator()
	ref := gen.schemaFor(reflect.TypeOf(CreateOrderReq{}))
	if ref.Ref != "#/components/schemas/CreateOrderReq" {
		t.Fatalf("expected ref to CreateOrderReq, got %+v", ref)
	}
	order := gen.schemas["CreateOrderReq"]
	if order == nil || order.Properties["address"].Ref != "#/components/schemas/Address" {
		t.Fatalf("expected nested Address ref, got %+v", order)
	}
	if order.Properties["created_at"].Format != "date-time" || order.Properties["raw"].Format != "byte" {
		t.Fatalf("expected date-time and byte formats, got %+v", order.Properties)
	}
	if order.Properties["meta"].AdditionalProperties == nil {
		t.Fatalf("expected map additionalProperties, got %+v", order.Properties["meta"])
	}
	if _, exists := order.Properties["Secret"]; exists {
		t.Fatal("json:\"-\" field Secret must be skipped")
	}
	node := gen.schemas["RecursiveNode"]
	if node == nil || node.Properties["next"].AnyOf[0].Ref != "#/components/schemas/RecursiveNode" {
		t.Fatalf("expected RecursiveNode self-ref, got %+v", node)
	}
}

func TestBuildAndRegister(t *testing.T) {
	type Base struct {
		ID string `json:"id" validate:"required"`
	}
	type Node struct {
		Name string `json:"name" validate:"required"`
		Next *Node  `json:"next,omitempty"`
	}
	type CreateItemReq struct {
		Base
		Name     string            `json:"name" validate:"required,min=2,max=50"`
		Category string            `json:"category,omitempty" validate:"omitempty,oneof=tool weapon relic"`
		Email    string            `json:"email,omitempty" validate:"omitempty,email"`
		URL      string            `json:"url,omitempty" validate:"omitempty,url"`
		Tags     []string          `json:"tags,omitempty" validate:"omitempty,min=1,max=4"`
		Meta     map[string]string `json:"meta,omitempty"`
		Note     *string           `json:"note,omitempty"`
		When     time.Time         `json:"when,omitempty"`
		Tree     *Node             `json:"tree,omitempty"`
		Hidden   string            `json:"-"`
	}
	type ItemRes struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}

	r := router.New()

	// Register OpenAPI BEFORE routes to verify lazy capture.
	Register(r, Config{
		Title:       "Test <API>",
		Version:     "1.2.3",
		Description: "Sample API",
		Servers:     []Server{{URL: "http://localhost:8080"}},
	})

	api := r.Group("/api/v1")
	router.HandleTyped(api, "POST /items", func(ctx context.Context, req CreateItemReq) (ItemRes, error) {
		return ItemRes{ID: "1", Name: req.Name}, nil
	},
		router.WithStatus(http.StatusCreated),
		router.WithSummary("Create item"),
		router.WithTags("items"),
		router.WithOperationID("createItem"),
	)
	router.HandleTyped(api, "GET /items/{id}", func(ctx context.Context, _ router.Empty) (ItemRes, error) {
		return ItemRes{ID: "1"}, nil
	}, router.WithSummary("Get item"))

	// Request /openapi.json.
	specRec := httptest.NewRecorder()
	r.ServeHTTP(specRec, httptest.NewRequest(http.MethodGet, DefaultSpecPath, nil))
	if specRec.Code != http.StatusOK {
		t.Fatalf("GET /openapi.json status %d, want 200", specRec.Code)
	}
	var doc Document
	if err := json.NewDecoder(specRec.Body).Decode(&doc); err != nil {
		t.Fatalf("decode spec: %v", err)
	}

	if doc.OpenAPI != OpenAPIVersion {
		t.Fatalf("got openapi %q, want %q", doc.OpenAPI, OpenAPIVersion)
	}
	if doc.Info.Title != "Test <API>" || doc.Info.Version != "1.2.3" {
		t.Fatalf("unexpected info: %+v", doc.Info)
	}
	if _, ok := doc.Paths[DefaultSpecPath]; ok {
		t.Fatal("openapi spec path should not document itself")
	}

	postOp := doc.Paths["/api/v1/items"]["post"]
	if postOp == nil || postOp.OperationID != "createItem" || postOp.Summary != "Create item" {
		t.Fatalf("unexpected POST /api/v1/items op: %+v", postOp)
	}
	if postOp.RequestBody == nil || postOp.Responses["201"].Content["application/json"].Schema == nil {
		t.Fatalf("missing requestBody or 201 response schema: %+v", postOp)
	}
	if postOp.Responses["422"].Content["application/problem+json"].Schema == nil {
		t.Fatal("expected 422 Problem Details response for typed POST with request body")
	}

	getOp := doc.Paths["/api/v1/items/{id}"]["get"]
	if getOp == nil || len(getOp.Parameters) != 1 || getOp.Parameters[0].Name != "id" || !getOp.Parameters[0].Required {
		t.Fatalf("expected required path param id on GET /api/v1/items/{id}: %+v", getOp)
	}

	reqSchema := doc.Components.Schemas["CreateItemReq"]
	if reqSchema == nil {
		t.Fatalf("missing CreateItemReq schema in %+v", doc.Components.Schemas)
	}
	if _, hiddenExists := reqSchema.Properties["Hidden"]; hiddenExists {
		t.Fatal("json:\"-\" field must not appear in OpenAPI schema")
	}
	if _, embeddedExists := reqSchema.Properties["id"]; !embeddedExists {
		t.Fatal("embedded struct field id must be flattened into CreateItemReq properties")
	}
	if !slices.Contains(reqSchema.Required, "id") || !slices.Contains(reqSchema.Required, "name") {
		t.Fatalf("expected id and name in required, got %v", reqSchema.Required)
	}
	if slices.Contains(reqSchema.Required, "note") || slices.Contains(reqSchema.Required, "category") {
		t.Fatalf("optional fields must not be required, got %v", reqSchema.Required)
	}
	if name := reqSchema.Properties["name"]; name.MinLength == nil || *name.MinLength != 2 || name.MaxLength == nil || *name.MaxLength != 50 {
		t.Fatalf("expected minLength=2 maxLength=50 on name, got %+v", name)
	}
	if cat := reqSchema.Properties["category"]; len(cat.Enum) != 3 {
		t.Fatalf("expected 3 enum values on category, got %+v", cat.Enum)
	}
	if email := reqSchema.Properties["email"]; email.Format != "email" {
		t.Fatalf("expected format=email, got %+v", email)
	}
	if u := reqSchema.Properties["url"]; u.Format != "uri" {
		t.Fatalf("expected format=uri, got %+v", u)
	}
	if note := reqSchema.Properties["note"]; note.Type == nil {
		t.Fatalf("expected nullable string type on note, got %+v", note)
	}

	// Self-referencing Node must exist once and reference itself via anyOf/$ref.
	nodeSchema := doc.Components.Schemas["Node"]
	if nodeSchema == nil || nodeSchema.Properties["next"] == nil || len(nodeSchema.Properties["next"].AnyOf) != 2 {
		t.Fatalf("expected recursive Node.next anyOf [$ref, null], got %+v", nodeSchema)
	}
	if nodeSchema.Properties["next"].AnyOf[0].Ref != "#/components/schemas/Node" {
		t.Fatalf("expected $ref to Node, got %+v", nodeSchema.Properties["next"].AnyOf[0])
	}

	// Verify /docs HTML escaping.
	docsRec := httptest.NewRecorder()
	r.ServeHTTP(docsRec, httptest.NewRequest(http.MethodGet, DefaultDocsPath, nil))
	if docsRec.Code != http.StatusOK {
		t.Fatalf("GET /docs status %d, want 200", docsRec.Code)
	}
	if !strings.Contains(docsRec.Body.String(), "Test &lt;API&gt;") {
		t.Fatal("expected docs HTML to escape title")
	}
}

func TestDisableDocs(t *testing.T) {
	r := router.New()
	Register(r, Config{
		Title:       "Prod API",
		DisableDocs: true,
	})

	specRec := httptest.NewRecorder()
	r.ServeHTTP(specRec, httptest.NewRequest(http.MethodGet, DefaultSpecPath, nil))
	if specRec.Code != http.StatusOK {
		t.Fatalf("GET /openapi.json status %d, want 200", specRec.Code)
	}

	docsRec := httptest.NewRecorder()
	r.ServeHTTP(docsRec, httptest.NewRequest(http.MethodGet, DefaultDocsPath, nil))
	if docsRec.Code != http.StatusNotFound {
		t.Fatalf("GET /docs with DisableDocs=true got status %d, want 404", docsRec.Code)
	}
}

func TestNormalizePathExactAndWildcard(t *testing.T) {
	path, params := normalizePath("/files/{filepath...}")
	if path != "/files/{filepath}" || len(params) != 1 || params[0].Name != "filepath" {
		t.Fatalf("got path=%q params=%+v", path, params)
	}
	exact, params2 := normalizePath("/api/{$}")
	if exact != "/api/" || len(params2) != 0 {
		t.Fatalf("got exact=%q params=%+v", exact, params2)
	}
}

func TestDuplicateStructNamesDeduplicated(t *testing.T) {
	gen := newSchemaGenerator()
	var s1, s2 *Schema
	{
		type Payload struct{ A string }
		s1 = gen.schemaFor(reflect.TypeOf(Payload{}))
	}
	{
		type Payload struct{ B int }
		s2 = gen.schemaFor(reflect.TypeOf(Payload{}))
	}
	if s1.Ref == s2.Ref {
		t.Fatalf("expected distinct schema refs for distinct Payload types, both got %q", s1.Ref)
	}
}

func TestOpenAPIFreezesRouterOnFirstRequest(t *testing.T) {
	r := router.New()
	Register(r, Config{Title: "Frozen API"})
	router.HandleTyped(r, "GET /items", func(ctx context.Context, _ router.Empty) (router.Empty, error) {
		return router.Empty{}, nil
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, DefaultSpecPath, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d, want 200", rec.Code)
	}

	defer func() {
		if recover() == nil {
			t.Fatal("expected panic when registering route after OpenAPI froze router")
		}
	}()
	router.HandleTyped(r, "GET /late", func(ctx context.Context, _ router.Empty) (router.Empty, error) {
		return router.Empty{}, nil
	})
}

func TestSchemaMatchesRuntime(t *testing.T) {
	// SEC-05: required pointer fields must not advertise null, and
	// WithDisallowUnknownFields must emit additionalProperties:false on the
	// request schema without mutating the shared response schema.
	type Item struct {
		Name *string `json:"name" validate:"required"`
		Note *string `json:"note,omitempty"`
	}

	r := router.New()
	router.HandleTyped(r, "POST /items", func(ctx context.Context, req Item) (Item, error) {
		return req, nil
	}, router.WithDisallowUnknownFields())

	doc := Build(r, Config{Title: "Parity", Version: "1.0.0"})
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal doc: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal doc: %v", err)
	}

	op := parsed["paths"].(map[string]any)["/items"].(map[string]any)["post"].(map[string]any)
	reqSchema := op["requestBody"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
	if reqSchema["additionalProperties"] != false {
		t.Fatalf("expected request schema additionalProperties=false, got %#v", reqSchema["additionalProperties"])
	}
	props := reqSchema["properties"].(map[string]any)
	if got := props["name"].(map[string]any)["type"]; got != "string" {
		t.Fatalf("required *string must emit type \"string\" (non-nullable), got %#v", got)
	}
	noteType, ok := props["note"].(map[string]any)["type"].([]any)
	if !ok || len(noteType) != 2 {
		t.Fatalf("optional *string must stay nullable, got %#v", props["note"])
	}

	// Response component schema must remain unaffected (no forced additionalProperties:false).
	resRef := parsed["components"].(map[string]any)["schemas"].(map[string]any)["Item"].(map[string]any)
	if _, exists := resRef["additionalProperties"]; exists {
		t.Fatalf("response component schema must not be mutated with additionalProperties, got %#v", resRef)
	}
}

func TestExactIntegerSchemaBounds(t *testing.T) {
	// R-02: 64-bit integer bounds must marshal as exact decimal JSON numbers
	// without float64 precision loss.
	type Bounds struct {
		Signed   int64  `json:"signed" validate:"min=9007199254740993,max=9223372036854775807"`
		Unsigned uint64 `json:"unsigned" validate:"min=1,max=18446744073709551615"`
	}
	s := BuildStandaloneSchema(reflect.TypeOf(Bounds{}))
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	body := string(raw)
	for _, exact := range []string{
		`"minimum":9007199254740993`,
		`"maximum":9223372036854775807`,
		`"maximum":18446744073709551615`,
	} {
		if !strings.Contains(body, exact) {
			t.Fatalf("R-02 regression: expected exact bound %s in schema JSON, got %s", exact, body)
		}
	}
}
