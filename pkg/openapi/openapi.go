// Package openapi generates OpenAPI 3.1 specifications directly from Velsu
// routes and Go structs, and serves optional interactive API documentation.
package openapi

import (
	"encoding/json"
	"html"
	"log/slog"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/nagakotesh1994/velsu/pkg/response"
	"github.com/nagakotesh1994/velsu/pkg/router"
)

const (
	// OpenAPIVersion is the OpenAPI specification version emitted by Build.
	OpenAPIVersion = "3.1.0"
	// DefaultSpecPath is the default route path for the generated OpenAPI JSON document.
	DefaultSpecPath = "/openapi.json"
	// DefaultDocsPath is the default route path for the interactive API docs UI.
	DefaultDocsPath = "/docs"
)

var (
	emptyType      = reflect.TypeOf(router.Empty{})
	problemType    = reflect.TypeOf(response.Problem{})
	pathParamRegex = regexp.MustCompile(`\{([^}/]+)\}`)
)

// Config configures OpenAPI document generation and HTTP endpoints.
type Config struct {
	Title          string
	Version        string
	Description    string
	Servers        []Server
	SpecPath       string
	DocsPath       string
	DisableDocs    bool
	IncludeUntyped bool
}

func (c *Config) applyDefaults() {
	if c.Title == "" {
		c.Title = "Velsu API"
	}
	if c.Version == "" {
		c.Version = "0.1.0"
	}
	if c.SpecPath == "" {
		c.SpecPath = DefaultSpecPath
	}
	if c.DocsPath == "" {
		c.DocsPath = DefaultDocsPath
	}
}

// Document represents an OpenAPI 3.1 root object.
type Document struct {
	OpenAPI    string              `json:"openapi"`
	Info       Info                `json:"info"`
	Servers    []Server            `json:"servers,omitempty"`
	Paths      map[string]PathItem `json:"paths"`
	Components *Components         `json:"components,omitempty"`
}

// Info holds API metadata.
type Info struct {
	Title       string `json:"title"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
}

// Server describes a target server base URL.
type Server struct {
	URL         string `json:"url"`
	Description string `json:"description,omitempty"`
}

// PathItem maps lowercase HTTP methods to Operations.
type PathItem map[string]*Operation

// Operation describes a single HTTP API operation.
type Operation struct {
	OperationID string              `json:"operationId,omitempty"`
	Summary     string              `json:"summary,omitempty"`
	Description string              `json:"description,omitempty"`
	Tags        []string            `json:"tags,omitempty"`
	Parameters  []Parameter         `json:"parameters,omitempty"`
	RequestBody *RequestBody        `json:"requestBody,omitempty"`
	Responses   map[string]Response `json:"responses"`
}

// Parameter describes an OpenAPI operation parameter (e.g. path parameter).
type Parameter struct {
	Name     string  `json:"name"`
	In       string  `json:"in"`
	Required bool    `json:"required"`
	Schema   *Schema `json:"schema"`
}

// RequestBody describes a JSON request payload.
type RequestBody struct {
	Required bool                 `json:"required,omitempty"`
	Content  map[string]MediaType `json:"content"`
}

// Response describes an HTTP response for a status code.
type Response struct {
	Description string               `json:"description"`
	Content     map[string]MediaType `json:"content,omitempty"`
}

// MediaType pairs a content type with its Schema.
type MediaType struct {
	Schema *Schema `json:"schema"`
}

// Components holds reusable OpenAPI schemas.
type Components struct {
	Schemas map[string]*Schema `json:"schemas,omitempty"`
}

// Build constructs an OpenAPI 3.1 Document from all routes registered on r.
func Build(r router.Registrar, cfg Config) Document {
	cfg.applyDefaults()
	gen := newSchemaGenerator()

	doc := Document{
		OpenAPI: OpenAPIVersion,
		Info: Info{
			Title:       cfg.Title,
			Version:     cfg.Version,
			Description: cfg.Description,
		},
		Servers: cfg.Servers,
		Paths:   make(map[string]PathItem),
	}

	routes := r.BaseRouter().Routes()

	for _, rt := range routes {
		if rt.Method == "" {
			continue
		}
		if rt.Path == cfg.SpecPath || (!cfg.DisableDocs && rt.Path == cfg.DocsPath) {
			continue
		}
		if !rt.IsTyped && !cfg.IncludeUntyped {
			continue
		}

		openAPIPath, params := normalizePath(rt.Path)
		methodKey := strings.ToLower(rt.Method)

		op := &Operation{
			OperationID: rt.OperationID,
			Summary:     rt.Summary,
			Description: rt.Description,
			Tags:        rt.Tags,
			Parameters:  params,
			Responses:   make(map[string]Response),
		}

		if rt.IsTyped {
			if rt.RequestType != nil && rt.RequestType != emptyType {
				bodyType := rt.RequestType
				if len(rt.Parameters) > 0 {
					bodyType = rt.BodyType
					for _, p := range rt.Parameters {
						schema := gen.schemaFor(p.Type)
						required := applyValidateTagToSchema(schema, p.Type, p.Validation)
						if p.In == "path" {
							for i := range op.Parameters {
								if op.Parameters[i].Name == p.Name {
									op.Parameters[i].Schema = schema
								}
							}
						} else {
							op.Parameters = append(op.Parameters, Parameter{Name: p.Name, In: p.In, Required: required, Schema: schema})
						}
					}
					op.Responses["400"] = Response{Description: "Invalid path or query parameter"}
				}
				if bodyType != nil {
					reqSchema := gen.schemaFor(bodyType)
					if rt.DisallowUnknownFields {
						reqSchema = closedObjectSchema(gen, reqSchema)
					}
					op.RequestBody = &RequestBody{
						Required: true,
						Content: map[string]MediaType{
							"application/json": {Schema: reqSchema},
						},
					}
				}
				probSchema := gen.schemaFor(problemType)
				op.Responses[strconv.Itoa(http.StatusUnprocessableEntity)] = Response{
					Description: "Validation Error (RFC 9457 Problem Details)",
					Content: map[string]MediaType{
						"application/problem+json": {Schema: probSchema},
					},
				}
			}

			status := rt.SuccessStatus
			if status == 0 {
				status = http.StatusOK
			}
			statusKey := strconv.Itoa(status)
			desc := http.StatusText(status)
			if desc == "" {
				desc = "Success"
			}

			if rt.ResponseType != nil && rt.ResponseType != emptyType && status != http.StatusNoContent {
				op.Responses[statusKey] = Response{
					Description: desc,
					Content: map[string]MediaType{
						"application/json": {Schema: gen.schemaFor(rt.ResponseType)},
					},
				}
			} else {
				op.Responses[statusKey] = Response{Description: desc}
			}
		} else {
			op.Responses["200"] = Response{Description: "OK"}
		}

		item, ok := doc.Paths[openAPIPath]
		if !ok {
			item = make(PathItem)
			doc.Paths[openAPIPath] = item
		}
		item[methodKey] = op
	}

	if len(gen.schemas) > 0 {
		doc.Components = &Components{Schemas: gen.schemas}
	}
	return doc
}

// Register mounts GET <SpecPath> (default /openapi.json) and, unless cfg.DisableDocs
// is true, GET <DocsPath> (default /docs) on r.
// The OpenAPI document is built lazily on the first request to SpecPath so it captures
// all routes regardless of whether Register is called before or after route registration.
func Register(r router.Registrar, cfg Config) {
	cfg.applyDefaults()
	base := r.BaseRouter()
	logger := base.Logger()

	var (
		once     sync.Once
		payload  []byte
		buildErr error
	)

	base.Get(cfg.SpecPath, func(w http.ResponseWriter, req *http.Request) {
		once.Do(func() {
			base.Freeze()
			doc := Build(base, cfg)
			payload, buildErr = json.MarshalIndent(doc, "", "  ")
		})
		if buildErr != nil {
			logger.ErrorContext(req.Context(), "failed to build OpenAPI specification", slog.Any("error", buildErr))
			if err := response.Error(w, http.StatusInternalServerError, "OPENAPI_ERROR", "failed to generate OpenAPI document"); err != nil {
				logger.ErrorContext(req.Context(), "failed to write OpenAPI error response", slog.Any("error", err))
			}
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write(payload); err != nil {
			logger.ErrorContext(req.Context(), "failed to write OpenAPI specification", slog.Any("error", err))
		}
	})

	if !cfg.DisableDocs {
		base.Get(cfg.DocsPath, DocsHandler(cfg.SpecPath, cfg.Title))
	}
}

// DocsHandler returns an http.HandlerFunc serving a self-contained, zero-CDN
// interactive HTML documentation viewer that loads the OpenAPI JSON from specURL.
func DocsHandler(specURL, title string) http.HandlerFunc {
	if title == "" {
		title = "Velsu API Docs"
	}
	escapedTitle := html.EscapeString(title)
	specURLJSON, _ := json.Marshal(specURL)

	page := `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>` + escapedTitle + `</title>
  <style>
    :root { color-scheme: light dark; font-family: system-ui, -apple-system, sans-serif; }
    body { margin: 0 auto; max-width: 960px; padding: 2rem 1.25rem; line-height: 1.5; }
    header { border-bottom: 1px solid #8884; padding-bottom: 1rem; margin-bottom: 1.5rem; }
    h1 { margin: 0 0 .25rem; font-size: 1.75rem; }
    .meta { opacity: .75; font-size: .95rem; }
    .op { border: 1px solid #8884; border-radius: 8px; margin-bottom: .75rem; overflow: hidden; }
    .op-head { display: flex; align-items: center; gap: .75rem; padding: .65rem .9rem; cursor: pointer; background: #8881; }
    .method { font-weight: 700; font-size: .78rem; padding: .15rem .45rem; border-radius: 4px; text-transform: uppercase; color: #fff; background: #2563eb; }
    .method.post { background: #16a34a; }
    .method.put, .method.patch { background: #d97706; }
    .method.delete { background: #dc2626; }
    .path { font-family: ui-monospace, SFMono-Regular, monospace; font-weight: 600; }
    .summary { opacity: .75; margin-left: auto; font-size: .9rem; }
    .op-body { display: none; padding: .9rem; border-top: 1px solid #8883; }
    .op.open .op-body { display: block; }
    pre { background: #8881; padding: .75rem; border-radius: 6px; overflow: auto; font-size: .82rem; }
  </style>
</head>
<body>
  <header>
    <h1 id="api-title">` + escapedTitle + `</h1>
    <div class="meta" id="api-meta">Loading OpenAPI specification…</div>
  </header>
  <main id="ops"></main>
  <script>
    const specUrl = ` + string(specURLJSON) + `;
    fetch(specUrl).then(r => r.json()).then(spec => {
      document.getElementById('api-title').textContent = spec.info?.title || 'API Docs';
      document.getElementById('api-meta').textContent =
        'OpenAPI ' + (spec.openapi || '3.1.0') + ' • v' + (spec.info?.version || '') +
        (spec.info?.description ? ' — ' + spec.info.description : '');
      const root = document.getElementById('ops');
      const paths = Object.keys(spec.paths || {}).sort();
      for (const path of paths) {
        const item = spec.paths[path];
        for (const method of Object.keys(item).sort()) {
          const op = item[method];
          const el = document.createElement('section');
          el.className = 'op';
          const head = document.createElement('div');
          head.className = 'op-head';
          const badge = document.createElement('span');
          badge.className = 'method ' + method;
          badge.textContent = method;
          const p = document.createElement('span');
          p.className = 'path';
          p.textContent = path;
          const s = document.createElement('span');
          s.className = 'summary';
          s.textContent = op.summary || '';
          head.append(badge, p, s);
          const body = document.createElement('div');
          body.className = 'op-body';
          const pre = document.createElement('pre');
          pre.textContent = JSON.stringify(op, null, 2);
          body.append(pre);
          head.addEventListener('click', () => el.classList.toggle('open'));
          el.append(head, body);
          root.append(el);
        }
      }
      if (spec.components?.schemas) {
        const details = document.createElement('section');
        details.className = 'op';
        const head = document.createElement('div');
        head.className = 'op-head';
        const p = document.createElement('span');
        p.className = 'path';
        p.textContent = 'Schemas (' + Object.keys(spec.components.schemas).length + ')';
        head.append(p);
        const body = document.createElement('div');
        body.className = 'op-body';
        const pre = document.createElement('pre');
        pre.textContent = JSON.stringify(spec.components.schemas, null, 2);
        body.append(pre);
        head.addEventListener('click', () => details.classList.toggle('open'));
        details.append(head, body);
        root.append(details);
      }
    }).catch(err => {
      document.getElementById('api-meta').textContent = 'Failed to load spec: ' + err;
    });
  </script>
</body>
</html>`

	body := []byte(page)
	return func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write(body); err != nil {
			slog.Default().ErrorContext(req.Context(), "failed to write OpenAPI docs HTML", slog.Any("error", err))
		}
	}
}

func normalizePath(path string) (openAPIPath string, params []Parameter) {
	// Strip Go 1.22 ServeMux exact-match anchor "{$}".
	openAPIPath = strings.ReplaceAll(path, "/{$}", "/")
	matches := pathParamRegex.FindAllStringSubmatch(openAPIPath, -1)
	for _, m := range matches {
		name := strings.TrimSuffix(m[1], "...")
		if name == "" {
			continue
		}
		if name != m[1] {
			openAPIPath = strings.ReplaceAll(openAPIPath, m[0], "{"+name+"}")
		}
		params = append(params, Parameter{
			Name:     name,
			In:       "path",
			Required: true,
			Schema:   &Schema{Type: "string"},
		})
	}
	return openAPIPath, params
}

// closedObjectSchema returns a schema equivalent to s with
// additionalProperties: false when s is an object schema without mutating any
// shared component schema that may also be used as a response type (SEC-05).
func closedObjectSchema(gen *schemaGenerator, s *Schema) *Schema {
	if s == nil {
		return nil
	}
	if s.Ref == "" {
		if s.Type == "object" && s.AdditionalProperties == nil {
			cp := *s
			cp.AdditionalProperties = false
			return &cp
		}
		return s
	}
	name := strings.TrimPrefix(s.Ref, gen.refPrefix)
	target, ok := gen.schemas[name]
	if !ok || target.Type != "object" || target.AdditionalProperties != nil {
		return s
	}
	cp := *target
	cp.AdditionalProperties = false
	return &cp
}
