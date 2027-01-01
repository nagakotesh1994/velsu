package router

import (
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"github.com/nagakotesh1994/velsu/pkg/response"
)

// WithParams binds a flat request struct from path and query tags on HTTP routes.
// Use scalar string, integer and bool parameters. An optional body:"json"
// struct field receives the JSON body. This option is for HTTP routes only.
func WithParams() HandlerOption {
	return func(c *handlerConfig) { c.params = true }
}

// Parameter describes a registered request field for schema generation.
type Parameter struct {
	Name, In   string
	Type       reflect.Type
	Validation string
}

type paramBinding struct {
	index int
	param Parameter
	set   func(reflect.Value, string) error
}

func compileParams(t reflect.Type, path string) ([]paramBinding, int) {
	bodyIndex := -1
	if t.Kind() != reflect.Struct {
		panic("router: WithParams requires a struct")
	}
	var result []paramBinding
	seen := map[string]bool{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, p := f.Tag.Lookup("path")
		query, q := f.Tag.Lookup("query")
		body, hasBody := f.Tag.Lookup("body")
		if !f.IsExported() {
			if p || q || hasBody {
				panic("router: cannot bind unexported field " + f.Name)
			}
			continue
		}
		if hasBody {
			if body != "json" || p || q || bodyIndex >= 0 || f.Anonymous || f.Type.Kind() != reflect.Struct || strings.SplitN(f.Tag.Get("json"), ",", 2)[0] == "-" {
				panic("router: expected a single JSON body struct on " + f.Name)
			}
			bodyIndex = i
			continue
		}
		in := "path"
		if q {
			name = query
			in = "query"
		}
		if p == q || name == "" || strings.ContainsAny(name, "{}&,= \t\n") || f.Anonymous || strings.SplitN(f.Tag.Get("json"), ",", 2)[0] == "-" {
			panic("router: expected one path or query tag on " + f.Name)
		}
		if seen[in+":"+name] {
			panic("router: duplicate " + in + " parameter " + name)
		}
		seen[in+":"+name] = true
		if p && !strings.Contains(path, "{"+name+"}") && !strings.Contains(path, "{"+name+"...}") {
			panic("router: path parameter not found: " + name)
		}
		b := paramBinding{index: i, param: Parameter{Name: name, In: in, Type: f.Type, Validation: f.Tag.Get("validate")}}
		switch f.Type.Kind() {
		case reflect.String:
			b.set = func(v reflect.Value, s string) error { v.SetString(s); return nil }
		case reflect.Bool:
			b.set = func(v reflect.Value, s string) error {
				if s != "true" && s != "false" {
					return errors.New("expected boolean")
				}
				v.SetBool(s == "true")
				return nil
			}
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			bits := f.Type.Bits()
			b.set = func(v reflect.Value, s string) error {
				n, e := strconv.ParseInt(s, 10, bits)
				if e == nil {
					v.SetInt(n)
				}
				return e
			}
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			bits := f.Type.Bits()
			b.set = func(v reflect.Value, s string) error {
				n, e := strconv.ParseUint(s, 10, bits)
				if e == nil {
					v.SetUint(n)
				}
				return e
			}
		default:
			panic("router: unsupported parameter type on " + f.Name)
		}
		result = append(result, b)
	}
	if len(result) == 0 {
		panic("router: WithParams requires at least one parameter")
	}
	return result, bodyIndex
}

const maxRawQueryBytes = 16 << 10 // 16 KiB query-string DoS guard

func bindParams(r *http.Request, dst any, plan []paramBinding) error {
	var (
		query       url.Values
		parsedQuery bool
	)
	v := reflect.ValueOf(dst).Elem()
	for _, b := range plan {
		name := b.param.Name
		var raw string
		if b.param.In == "path" {
			raw = r.PathValue(name)
		} else {
			if r.URL.RawQuery == "" {
				continue
			}
			if !parsedQuery {
				if len(r.URL.RawQuery) > maxRawQueryBytes {
					return response.NewProblemError(http.StatusBadRequest, "INVALID_PARAMETER", "query string exceeds maximum allowed size")
				}
				var err error
				query, err = url.ParseQuery(r.URL.RawQuery)
				if err != nil {
					return response.NewProblemError(http.StatusBadRequest, "INVALID_PARAMETER", "invalid query string")
				}
				parsedQuery = true
			}
			values, ok := query[name]
			if !ok {
				continue
			}
			if len(values) != 1 {
				return response.NewProblemError(http.StatusBadRequest, "INVALID_PARAMETER", "duplicate query parameter: "+name)
			}
			raw = values[0]
		}
		if err := b.set(v.Field(b.index), raw); err != nil {
			return response.NewProblemError(http.StatusBadRequest, "INVALID_PARAMETER", "invalid "+b.param.In+" parameter: "+name)
		}
	}
	return nil
}
