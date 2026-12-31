package openapi

import (
	"encoding/json"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	timeType      = reflect.TypeOf(time.Time{})
	byteSliceType = reflect.TypeOf([]byte(nil))
)

// Schema represents a subset of JSON Schema 2020-12 / OpenAPI 3.1 Schema Object.
type Schema struct {
	Ref                  string             `json:"$ref,omitempty"`
	Type                 any                `json:"type,omitempty"` // string or []string (for nullable in OpenAPI 3.1)
	Format               string             `json:"format,omitempty"`
	Properties           map[string]*Schema `json:"properties,omitempty"`
	Required             []string           `json:"required,omitempty"`
	Items                *Schema            `json:"items,omitempty"`
	AdditionalProperties any                `json:"additionalProperties,omitempty"`
	AnyOf                []*Schema          `json:"anyOf,omitempty"`
	Enum                 []any              `json:"enum,omitempty"`
	MinLength            *int               `json:"minLength,omitempty"`
	MaxLength            *int               `json:"maxLength,omitempty"`
	Minimum              *json.Number       `json:"minimum,omitempty"`
	Maximum              *json.Number       `json:"maximum,omitempty"`
	MinItems             *int               `json:"minItems,omitempty"`
	MaxItems             *int               `json:"maxItems,omitempty"`
	MinProperties        *int               `json:"minProperties,omitempty"`
	MaxProperties        *int               `json:"maxProperties,omitempty"`
	Description          string             `json:"description,omitempty"`
}

type schemaGenerator struct {
	refPrefix string
	schemas   map[string]*Schema
	typeNames map[reflect.Type]string
	usedNames map[string]int
}

func newSchemaGenerator() *schemaGenerator {
	return &schemaGenerator{
		refPrefix: "#/components/schemas/",
		schemas:   make(map[string]*Schema),
		typeNames: make(map[reflect.Type]string),
		usedNames: make(map[string]int),
	}
}

// StandaloneSchema is a self-contained JSON Schema 2020-12 object with any
// referenced named structs embedded under "$defs". It is suitable for MCP tool
// inputSchema definitions and other non-OpenAPI consumers.
type StandaloneSchema struct {
	Type                 any                `json:"type,omitempty"`
	Format               string             `json:"format,omitempty"`
	Properties           map[string]*Schema `json:"properties,omitempty"`
	Required             []string           `json:"required,omitempty"`
	Items                *Schema            `json:"items,omitempty"`
	AdditionalProperties any                `json:"additionalProperties,omitempty"`
	AnyOf                []*Schema          `json:"anyOf,omitempty"`
	Enum                 []any              `json:"enum,omitempty"`
	MinLength            *int               `json:"minLength,omitempty"`
	MaxLength            *int               `json:"maxLength,omitempty"`
	Minimum              *json.Number       `json:"minimum,omitempty"`
	Maximum              *json.Number       `json:"maximum,omitempty"`
	MinItems             *int               `json:"minItems,omitempty"`
	MaxItems             *int               `json:"maxItems,omitempty"`
	MinProperties        *int               `json:"minProperties,omitempty"`
	MaxProperties        *int               `json:"maxProperties,omitempty"`
	Defs                 map[string]*Schema `json:"$defs,omitempty"`
}

// BuildStandaloneSchema generates a self-contained JSON Schema object for t.
// Named nested or recursive structs are placed in "$defs" and referenced via
// "#/$defs/<Name>".
func BuildStandaloneSchema(t reflect.Type) StandaloneSchema {
	if t == nil {
		return StandaloneSchema{Type: "object", Properties: map[string]*Schema{}}
	}
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}

	gen := &schemaGenerator{
		refPrefix: "#/$defs/",
		schemas:   make(map[string]*Schema),
		typeNames: make(map[reflect.Type]string),
		usedNames: make(map[string]int),
	}

	var root *Schema
	if t.Kind() == reflect.Struct {
		if t.Name() != "" {
			// Register root name first so any self-reference resolves to "#/$defs/<Name>".
			rootName := gen.registerStructName(t)
			built := gen.schemas[rootName]
			root = built
			// Keep $defs entry for rootName only if any schema references it
			// (direct self-ref or mutual recursion through another nested struct).
			refTarget := "#/$defs/" + rootName
			referenced := false
			for _, candidate := range gen.schemas {
				if schemaContainsRef(candidate, refTarget) {
					referenced = true
					break
				}
			}
			if !referenced {
				delete(gen.schemas, rootName)
			}
		} else {
			root = gen.buildStructSchema(t)
		}
	} else {
		root = gen.schemaFor(t)
	}

	out := StandaloneSchema{
		Type:                 root.Type,
		Format:               root.Format,
		Properties:           root.Properties,
		Required:             root.Required,
		Items:                root.Items,
		AdditionalProperties: root.AdditionalProperties,
		AnyOf:                root.AnyOf,
		Enum:                 root.Enum,
		MinLength:            root.MinLength,
		MaxLength:            root.MaxLength,
		Minimum:              root.Minimum,
		Maximum:              root.Maximum,
		MinItems:             root.MinItems,
		MaxItems:             root.MaxItems,
		MinProperties:        root.MinProperties,
		MaxProperties:        root.MaxProperties,
	}
	if len(gen.schemas) > 0 {
		out.Defs = gen.schemas
	}
	if out.Type == "object" && out.Properties == nil {
		out.Properties = map[string]*Schema{}
	}
	return out
}

func schemaContainsRef(s *Schema, target string) bool {
	if s == nil {
		return false
	}
	if s.Ref == target {
		return true
	}
	for _, prop := range s.Properties {
		if schemaContainsRef(prop, target) {
			return true
		}
	}
	if schemaContainsRef(s.Items, target) {
		return true
	}
	if ap, ok := s.AdditionalProperties.(*Schema); ok && schemaContainsRef(ap, target) {
		return true
	}
	for _, alt := range s.AnyOf {
		if schemaContainsRef(alt, target) {
			return true
		}
	}
	return false
}

func (g *schemaGenerator) schemaFor(t reflect.Type) *Schema {
	if t == nil {
		return &Schema{}
	}

	if t.Kind() == reflect.Ptr {
		inner := g.schemaFor(t.Elem())
		return makeNullable(inner)
	}

	if t == timeType {
		return &Schema{Type: "string", Format: "date-time"}
	}
	if t == byteSliceType {
		return &Schema{Type: "string", Format: "byte"}
	}

	switch t.Kind() {
	case reflect.Bool:
		return &Schema{Type: "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return &Schema{Type: "integer"}
	case reflect.Float32, reflect.Float64:
		return &Schema{Type: "number"}
	case reflect.String:
		return &Schema{Type: "string"}
	case reflect.Slice, reflect.Array:
		return &Schema{
			Type:  "array",
			Items: g.schemaFor(t.Elem()),
		}
	case reflect.Map:
		return &Schema{
			Type:                 "object",
			AdditionalProperties: g.schemaFor(t.Elem()),
		}
	case reflect.Interface:
		return &Schema{}
	case reflect.Struct:
		// Named structs go into components/schemas with a cycle guard placeholder
		// registered before recursing into fields.
		if t.Name() != "" {
			name := g.registerStructName(t)
			return &Schema{Ref: g.refPrefix + name}
		}
		return g.buildStructSchema(t)
	default:
		return &Schema{}
	}
}

func (g *schemaGenerator) registerStructName(t reflect.Type) string {
	if existing, ok := g.typeNames[t]; ok {
		return existing
	}

	base := sanitizeSchemaName(t.Name())
	name := base
	if count, exists := g.usedNames[base]; exists {
		count++
		g.usedNames[base] = count
		name = base + "_" + strconv.Itoa(count)
	} else {
		g.usedNames[base] = 1
	}

	g.typeNames[t] = name
	// Register placeholder BEFORE recursing so self-referencing structs resolve
	// cleanly to $ref without infinite recursion.
	placeholder := &Schema{Type: "object"}
	g.schemas[name] = placeholder

	built := g.buildStructSchema(t)
	*placeholder = *built
	return name
}

func (g *schemaGenerator) buildStructSchema(t reflect.Type) *Schema {
	props := make(map[string]*Schema)
	var required []string

	g.collectStructFields(t, props, &required, make(map[reflect.Type]bool))

	schema := &Schema{
		Type: "object",
	}
	if len(props) > 0 {
		schema.Properties = props
	}
	if len(required) > 0 {
		slices.Sort(required)
		required = slices.Compact(required)
		schema.Required = required
	}
	return schema
}

func (g *schemaGenerator) collectStructFields(t reflect.Type, props map[string]*Schema, required *[]string, activeEmbeds map[reflect.Type]bool) {
	if activeEmbeds[t] {
		return
	}
	activeEmbeds[t] = true
	defer delete(activeEmbeds, t)

	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if !field.IsExported() {
			continue
		}

		jsonName, hasJSONName, omitEmpty, asString, skip := parseJSONTag(field.Tag.Get("json"))
		if skip {
			continue
		}

		// Flatten anonymous embedded structs (and pointers to structs) unless
		// they specify an explicit JSON field name.
		if field.Anonymous && !hasJSONName {
			ft := field.Type
			for ft.Kind() == reflect.Ptr {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct && ft != timeType {
				g.collectStructFields(ft, props, required, activeEmbeds)
				continue
			}
		}

		name := field.Name
		if jsonName != "" {
			name = jsonName
		}

		validateTag := field.Tag.Get("validate")
		fs := g.schemaFor(field.Type)
		isPtr := field.Type.Kind() == reflect.Ptr
		hasRequired := hasRequiredRule(validateTag)
		// Required pointer fields reject nil at runtime, so their schema must
		// not advertise "null" as accepted (SEC-05).
		if isPtr && hasRequired {
			fs = g.schemaFor(field.Type.Elem())
		}
		if asString && fs.Ref == "" {
			fs = &Schema{Type: "string"}
		}

		applyValidateTagToSchema(fs, field.Type, validateTag)
		props[name] = fs

		if hasRequired || (!omitEmpty && !isPtr) {
			*required = append(*required, name)
		}
	}
}

func hasRequiredRule(tag string) bool {
	if tag == "" {
		return false
	}
	for _, raw := range strings.Split(tag, ",") {
		rule := strings.TrimSpace(raw)
		name, _, _ := strings.Cut(rule, "=")
		if name == "required" {
			return true
		}
	}
	return false
}

func applyValidateTagToSchema(s *Schema, fieldType reflect.Type, tag string) (hasRequired bool) {
	if tag == "" {
		return false
	}

	ft := fieldType
	for ft.Kind() == reflect.Ptr {
		ft = ft.Elem()
	}

	for _, raw := range strings.Split(tag, ",") {
		rule := strings.TrimSpace(raw)
		if rule == "" {
			continue
		}
		name, param, _ := strings.Cut(rule, "=")
		switch name {
		case "required":
			hasRequired = true
		case "min":
			switch ft.Kind() {
			case reflect.String:
				if n, err := strconv.Atoi(param); err == nil {
					s.MinLength = &n
				}
			case reflect.Map:
				if n, err := strconv.Atoi(param); err == nil {
					s.MinProperties = &n
				}
			case reflect.Slice, reflect.Array:
				if n, err := strconv.Atoi(param); err == nil {
					s.MinItems = &n
				}
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
				reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
				if num, ok := parseExactIntNumber(param, ft.Kind()); ok {
					s.Minimum = num
				}
			case reflect.Float32, reflect.Float64:
				if value, err := strconv.ParseFloat(param, 64); err == nil && !math.IsInf(value, 0) && !math.IsNaN(value) {
					n := json.Number(strconv.FormatFloat(value, 'g', -1, 64))
					s.Minimum = &n
				}
			}
		case "max":
			switch ft.Kind() {
			case reflect.String:
				if n, err := strconv.Atoi(param); err == nil {
					s.MaxLength = &n
				}
			case reflect.Map:
				if n, err := strconv.Atoi(param); err == nil {
					s.MaxProperties = &n
				}
			case reflect.Slice, reflect.Array:
				if n, err := strconv.Atoi(param); err == nil {
					s.MaxItems = &n
				}
			case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
				reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
				if num, ok := parseExactIntNumber(param, ft.Kind()); ok {
					s.Maximum = num
				}
			case reflect.Float32, reflect.Float64:
				if value, err := strconv.ParseFloat(param, 64); err == nil && !math.IsInf(value, 0) && !math.IsNaN(value) {
					n := json.Number(strconv.FormatFloat(value, 'g', -1, 64))
					s.Maximum = &n
				}
			}
		case "oneof":
			fields := strings.Fields(param)
			if len(fields) == 0 {
				continue
			}
			enum := make([]any, 0, len(fields))
			for _, f := range fields {
				switch ft.Kind() {
				case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
					reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
					if iv, err := strconv.ParseInt(f, 10, 64); err == nil {
						enum = append(enum, iv)
						continue
					}
					if uv, err := strconv.ParseUint(f, 10, 64); err == nil {
						enum = append(enum, uv)
						continue
					}
				case reflect.Float32, reflect.Float64:
					if fv, err := strconv.ParseFloat(f, 64); err == nil {
						enum = append(enum, fv)
						continue
					}
				}
				enum = append(enum, f)
			}
			s.Enum = enum
		case "email":
			if s.Ref == "" {
				s.Format = "email"
			}
		case "url":
			if s.Ref == "" {
				s.Format = "uri"
			}
		}
	}
	return hasRequired
}

// parseExactIntNumber validates an integer validation bound and preserves its
// exact decimal representation as json.Number so 64-bit bounds never lose
// precision through float64 (R-02).
func parseExactIntNumber(param string, kind reflect.Kind) (*json.Number, bool) {
	switch kind {
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		uv, err := strconv.ParseUint(param, 10, 64)
		if err != nil {
			return nil, false
		}
		n := json.Number(strconv.FormatUint(uv, 10))
		return &n, true
	default:
		iv, err := strconv.ParseInt(param, 10, 64)
		if err != nil {
			return nil, false
		}
		n := json.Number(strconv.FormatInt(iv, 10))
		return &n, true
	}
}

func makeNullable(s *Schema) *Schema {
	if s.Ref != "" {
		return &Schema{
			AnyOf: []*Schema{
				s,
				{Type: "null"},
			},
		}
	}
	switch t := s.Type.(type) {
	case string:
		cp := *s
		cp.Type = []string{t, "null"}
		return &cp
	case []string:
		if slices.Contains(t, "null") {
			return s
		}
		cp := *s
		cp.Type = append(slices.Clone(t), "null")
		return &cp
	default:
		return s
	}
}

func parseJSONTag(tag string) (name string, hasName, omitEmpty, asString, skip bool) {
	if tag == "-" {
		return "", false, false, false, true
	}
	parts := strings.Split(tag, ",")
	if parts[0] != "" {
		name = parts[0]
		hasName = true
	}
	for _, opt := range parts[1:] {
		switch opt {
		case "omitempty":
			omitEmpty = true
		case "string":
			asString = true
		}
	}
	return name, hasName, omitEmpty, asString, false
}

func sanitizeSchemaName(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '.' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "Anonymous"
	}
	return b.String()
}
