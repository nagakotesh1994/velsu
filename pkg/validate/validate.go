// Package validate provides a zero-dependency struct-tag validator that produces
// RFC 9457 Problem Details (422 Unprocessable Entity) errors with field details.
package validate

import (
	"fmt"
	"math"
	"net/mail"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/nagakotesh1994/velsu/pkg/response"
)

// FieldError describes a single validation failure.
type FieldError = response.FieldError

// Validate checks v against its `validate` struct tags, recursively traversing
// structs, pointers, slices, arrays, and maps.
// It returns nil when valid, or an RFC 9457 *response.ProblemError with HTTP 422
// and structured per-field errors when invalid.
func Validate(v any) error {
	errs := Struct(v)
	if len(errs) == 0 {
		return nil
	}
	return response.NewValidationError(errs)
}

// Struct validates v (struct, pointer, slice, array, or map) and returns all
// collected field errors. A typed nil pointer at the root is reported as a
// required error when passed directly.
func Struct(v any) []FieldError {
	if v == nil {
		return nil
	}
	rv := reflect.ValueOf(v)
	visited := make(map[uintptr]bool)
	var errs []FieldError
	validateRoot(rv, visited, &errs)
	return errs
}

// CompileType validates that all `validate` struct tags reachable from t are
// well-formed and compatible with their field types. It returns an error on the
// first incompatible, unknown, or malformed rule instead of silently ignoring it.
func CompileType(t reflect.Type) error {
	if t == nil {
		return nil
	}
	visited := make(map[reflect.Type]bool)
	return compileTypeRecursive(t, "", visited)
}

func compileTypeRecursive(t reflect.Type, path string, visited map[reflect.Type]bool) error {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}

	if visited[t] {
		return nil
	}
	visited[t] = true
	switch t.Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		return compileTypeRecursive(t.Elem(), path, visited)
	case reflect.Struct:

		for i := 0; i < t.NumField(); i++ {
			field := t.Field(i)
			if !field.IsExported() {
				continue
			}
			jsonName, hasJSONName, skip := parseJSONTag(field.Tag.Get("json"))
			if skip {
				continue
			}
			name := field.Name
			if jsonName != "" {
				name = jsonName
			}
			fieldPath := name
			if path != "" {
				fieldPath = path + "." + name
			}
			if field.Anonymous && !hasJSONName {
				fieldPath = path
			}

			if tag := field.Tag.Get("validate"); tag != "" {
				if err := CheckTagCompatibility(field.Type, tag); err != nil {
					label := fieldPath
					if label == "" {
						label = field.Name
					}
					return fmt.Errorf("validate: field %s: %w", label, err)
				}
			}

			if err := compileTypeRecursive(field.Type, fieldPath, visited); err != nil {
				return err
			}
		}
		fieldsFor(t)
	}
	return nil
}

// CheckTagCompatibility verifies that every rule in tag is known, well-formed,
// and supported for fieldType.
func CheckTagCompatibility(fieldType reflect.Type, tag string) error {
	ft := fieldType
	for ft.Kind() == reflect.Ptr {
		ft = ft.Elem()
	}
	kind := ft.Kind()

	for _, raw := range strings.Split(tag, ",") {
		rule := strings.TrimSpace(raw)
		if rule == "" {
			continue
		}
		name, param, _ := strings.Cut(rule, "=")
		switch name {
		case "omitempty", "required":
			// Valid on all field types.
		case "min", "max":
			if err := checkMinMaxCompat(kind, name, param); err != nil {
				return err
			}
		case "oneof":
			if err := checkOneOfCompat(kind, param); err != nil {
				return err
			}
		case "email", "url":
			if kind != reflect.String {
				return fmt.Errorf("rule %q is only supported on string fields, got %s", name, kind)
			}
		default:
			return fmt.Errorf("unknown validation rule %q", name)
		}
	}
	return nil
}

func checkMinMaxCompat(kind reflect.Kind, rule, param string) error {
	switch kind {
	case reflect.String, reflect.Slice, reflect.Array, reflect.Map:
		n, err := strconv.ParseInt(param, 10, 64)
		if err != nil || n < 0 {
			return fmt.Errorf("rule %q on %s requires a non-negative integer parameter, got %q", rule, kind, param)
		}
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if _, err := strconv.ParseInt(param, 10, 64); err != nil {
			return fmt.Errorf("rule %q on %s requires an int64 parameter, got %q", rule, kind, param)
		}
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if _, err := strconv.ParseUint(param, 10, 64); err != nil {
			return fmt.Errorf("rule %q on %s requires a uint64 parameter, got %q", rule, kind, param)
		}
		return nil
	case reflect.Float32, reflect.Float64:
		v, err := strconv.ParseFloat(param, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("rule %q on %s requires a finite float parameter, got %q", rule, kind, param)
		}
		return nil
	default:
		return fmt.Errorf("rule %q is not supported on %s fields", rule, kind)
	}
}

func checkOneOfCompat(kind reflect.Kind, param string) error {
	allowed := strings.Fields(param)
	if len(allowed) == 0 {
		return fmt.Errorf("rule \"oneof\" requires at least one allowed value")
	}
	switch kind {
	case reflect.String:
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		for _, a := range allowed {
			if _, err := strconv.ParseInt(a, 10, 64); err != nil {
				return fmt.Errorf("rule \"oneof\" value %q is not a valid %s", a, kind)
			}
		}
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		for _, a := range allowed {
			if _, err := strconv.ParseUint(a, 10, 64); err != nil {
				return fmt.Errorf("rule \"oneof\" value %q is not a valid %s", a, kind)
			}
		}
		return nil
	case reflect.Float32, reflect.Float64:
		for _, a := range allowed {
			v, err := strconv.ParseFloat(a, 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				return fmt.Errorf("rule \"oneof\" value %q is not a valid %s", a, kind)
			}
		}
		return nil
	default:
		return fmt.Errorf("rule \"oneof\" is not supported on %s fields", kind)
	}
}

func validateRoot(rv reflect.Value, visited map[uintptr]bool, errs *[]FieldError) {
	if rv.Kind() == reflect.Ptr && rv.IsNil() {
		*errs = append(*errs, FieldError{
			Field:   "$",
			Rule:    "required",
			Message: "request body must not be nil",
		})
		return
	}
	validateValue(rv, "", visited, errs)
}

func validateValue(rv reflect.Value, prefix string, visited map[uintptr]bool, errs *[]FieldError) {
	for rv.Kind() == reflect.Ptr || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return
		}
		if rv.Kind() == reflect.Ptr {
			ptr := rv.Pointer()
			if visited[ptr] {
				return
			}
			visited[ptr] = true
			defer delete(visited, ptr)
		}
		rv = rv.Elem()
	}

	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		for idx := 0; idx < rv.Len(); idx++ {
			elemPath := fmt.Sprintf("%s[%d]", prefix, idx)
			validateValue(rv.Index(idx), elemPath, visited, errs)
		}
		return
	case reflect.Map:
		if rv.IsNil() {
			return
		}
		// Sort formatted keys for deterministic validation error ordering.
		type mapEntry struct {
			label string
			val   reflect.Value
		}
		entries := make([]mapEntry, 0, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			entries = append(entries, mapEntry{
				label: fmt.Sprintf("%v", iter.Key().Interface()),
				val:   iter.Value(),
			})
		}
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].label < entries[j].label
		})
		for _, entry := range entries {
			elemPath := fmt.Sprintf("%s[%s]", prefix, entry.label)
			if prefix == "" {
				elemPath = entry.label
			}
			validateValue(entry.val, elemPath, visited, errs)
		}
		return
	case reflect.Struct:
		// Handled below.
	default:
		return
	}

	for _, field := range fieldsFor(rv.Type()) {
		fv := rv.Field(field.index)
		if field.flatten {
			applyTagRules(fv, field.name, field.rules, errs)
			validateValue(fv, prefix, visited, errs)
			continue
		}
		path := field.name
		if prefix != "" {
			path = prefix + "." + path
		}
		if applyTagRules(fv, path, field.rules, errs) {
			continue
		}

		// Recurse into nested structs, pointers, interfaces, slices, arrays, and maps.
		switch fv.Kind() {
		case reflect.Struct, reflect.Slice, reflect.Array, reflect.Map:
			validateValue(fv, path, visited, errs)
		case reflect.Ptr, reflect.Interface:
			if !fv.IsNil() {
				validateValue(fv, path, visited, errs)
			}
		}
	}
}

// Cache immutable field metadata by concrete Go type, never by request data.
type fieldPlan struct {
	index   int
	name    string
	flatten bool
	rules   []tagRule
}
type tagRule struct {
	name, param string
	choices     []string
}

var plans sync.Map // reflect.Type -> []fieldPlan

func fieldsFor(t reflect.Type) []fieldPlan {
	if v, ok := plans.Load(t); ok {
		return v.([]fieldPlan)
	}
	fields := make([]fieldPlan, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, named, skip := parseJSONTag(f.Tag.Get("json"))
		if skip {
			continue
		}
		if name == "" {
			name = f.Name
		}
		field := fieldPlan{index: i, name: name, flatten: f.Anonymous && !named}
		for raw := range strings.SplitSeq(f.Tag.Get("validate"), ",") {
			rule := strings.TrimSpace(raw)
			if rule == "" {
				continue
			}
			key, param, _ := strings.Cut(rule, "=")
			r := tagRule{name: key, param: param}
			if key == "oneof" {
				r.choices = strings.Fields(param)
			}
			field.rules = append(field.rules, r)
		}
		fields = append(fields, field)
	}
	actual, _ := plans.LoadOrStore(t, fields)
	return actual.([]fieldPlan)
}

// applyTagRules returns true when subsequent rules and nested checks should stop.
func applyTagRules(fv reflect.Value, path string, rules []tagRule, errs *[]FieldError) bool {
	for _, rule := range rules {
		name, param := rule.name, rule.param
		switch name {
		case "omitempty":
			if isEmpty(fv) {
				return true
			}
		case "required":
			if isEmpty(fv) {
				*errs = append(*errs, FieldError{
					Field:   path,
					Rule:    "required",
					Message: fmt.Sprintf("%s is required", path),
				})
				return true
			}
		case "min":
			checkMinMax(fv, path, "min", param, errs)
		case "max":
			checkMinMax(fv, path, "max", param, errs)
		case "oneof":
			checkOneOf(fv, path, param, rule.choices, errs)
		case "email":
			checkEmail(fv, path, errs)
		case "url":
			checkURL(fv, path, errs)
		default:
			*errs = append(*errs, FieldError{
				Field:   path,
				Rule:    name,
				Message: fmt.Sprintf("unknown validation rule %q", name),
			})
		}
	}
	return false
}

func checkMinMax(fv reflect.Value, path, rule, param string, errs *[]FieldError) {
	v, ok := deref(fv)
	if !ok {
		return
	}

	isMin := rule == "min"
	op := "at least"
	if !isMin {
		op = "at most"
	}

	switch v.Kind() {
	case reflect.String:
		bound, err := strconv.ParseInt(param, 10, 64)
		if err != nil || bound < 0 {
			*errs = append(*errs, FieldError{Field: path, Rule: rule, Message: fmt.Sprintf("invalid %s parameter %q", rule, param)})
			return
		}
		n := int64(utf8.RuneCountInString(v.String()))
		if (isMin && n < bound) || (!isMin && n > bound) {
			*errs = append(*errs, FieldError{
				Field:   path,
				Rule:    rule,
				Message: fmt.Sprintf("%s must be %s %s characters", path, op, param),
			})
		}
	case reflect.Slice, reflect.Array, reflect.Map:
		bound, err := strconv.ParseInt(param, 10, 64)
		if err != nil || bound < 0 {
			*errs = append(*errs, FieldError{Field: path, Rule: rule, Message: fmt.Sprintf("invalid %s parameter %q", rule, param)})
			return
		}
		n := int64(v.Len())
		if (isMin && n < bound) || (!isMin && n > bound) {
			*errs = append(*errs, FieldError{
				Field:   path,
				Rule:    rule,
				Message: fmt.Sprintf("%s must contain %s %s items", path, op, param),
			})
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		bound, err := strconv.ParseInt(param, 10, 64)
		if err != nil {
			*errs = append(*errs, FieldError{Field: path, Rule: rule, Message: fmt.Sprintf("invalid %s parameter %q", rule, param)})
			return
		}
		n := v.Int()
		if (isMin && n < bound) || (!isMin && n > bound) {
			*errs = append(*errs, FieldError{
				Field:   path,
				Rule:    rule,
				Message: fmt.Sprintf("%s must be %s %s", path, op, param),
			})
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		bound, err := strconv.ParseUint(param, 10, 64)
		if err != nil {
			*errs = append(*errs, FieldError{Field: path, Rule: rule, Message: fmt.Sprintf("invalid %s parameter %q", rule, param)})
			return
		}
		n := v.Uint()
		if (isMin && n < bound) || (!isMin && n > bound) {
			*errs = append(*errs, FieldError{
				Field:   path,
				Rule:    rule,
				Message: fmt.Sprintf("%s must be %s %s", path, op, param),
			})
		}
	case reflect.Float32, reflect.Float64:
		bound, err := strconv.ParseFloat(param, 64)
		if err != nil || math.IsNaN(bound) || math.IsInf(bound, 0) {
			*errs = append(*errs, FieldError{Field: path, Rule: rule, Message: fmt.Sprintf("invalid %s parameter %q", rule, param)})
			return
		}
		n := v.Float()
		if (isMin && n < bound) || (!isMin && n > bound) {
			*errs = append(*errs, FieldError{
				Field:   path,
				Rule:    rule,
				Message: fmt.Sprintf("%s must be %s %s", path, op, param),
			})
		}
	default:
		*errs = append(*errs, FieldError{
			Field:   path,
			Rule:    rule,
			Message: fmt.Sprintf("rule %q is not supported on %s fields", rule, v.Kind()),
		})
	}
}

func checkOneOf(fv reflect.Value, path, param string, allowed []string, errs *[]FieldError) {
	v, ok := deref(fv)
	if !ok {
		return
	}

	if len(allowed) == 0 {
		*errs = append(*errs, FieldError{
			Field:   path,
			Rule:    "oneof",
			Message: fmt.Sprintf("invalid oneof parameter %q", param),
		})
		return
	}

	matches := slices.ContainsFunc(allowed, func(choice string) bool {
		switch v.Kind() {
		case reflect.String:
			return v.String() == choice
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			n, err := strconv.ParseInt(choice, 10, 64)
			return err == nil && v.Int() == n
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			n, err := strconv.ParseUint(choice, 10, 64)
			return err == nil && v.Uint() == n
		case reflect.Float32, reflect.Float64:
			n, err := strconv.ParseFloat(choice, v.Type().Bits())
			return err == nil && v.Float() == n
		}
		return false
	})
	if !matches {
		*errs = append(*errs, FieldError{
			Field:   path,
			Rule:    "oneof",
			Message: fmt.Sprintf("%s must be one of [%s]", path, strings.Join(allowed, ", ")),
		})
	}
}

func checkEmail(fv reflect.Value, path string, errs *[]FieldError) {
	v, ok := deref(fv)
	if !ok {
		return
	}
	if v.Kind() != reflect.String {
		*errs = append(*errs, FieldError{
			Field:   path,
			Rule:    "email",
			Message: fmt.Sprintf("rule \"email\" is only supported on string fields, got %s", v.Kind()),
		})
		return
	}
	s := v.String()
	if !isValidEmail(s) {
		*errs = append(*errs, FieldError{
			Field:   path,
			Rule:    "email",
			Message: fmt.Sprintf("%s must be a valid email address", path),
		})
	}
}

func isValidEmail(s string) bool {
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return false
	}
	addr, err := mail.ParseAddress(s)
	if err != nil || addr.Address != s {
		return false
	}
	_, domain, ok := strings.Cut(s, "@")
	if !ok || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return false
	}
	return true
}

func checkURL(fv reflect.Value, path string, errs *[]FieldError) {
	v, ok := deref(fv)
	if !ok {
		return
	}
	if v.Kind() != reflect.String {
		*errs = append(*errs, FieldError{
			Field:   path,
			Rule:    "url",
			Message: fmt.Sprintf("rule \"url\" is only supported on string fields, got %s", v.Kind()),
		})
		return
	}
	s := v.String()
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		*errs = append(*errs, FieldError{
			Field:   path,
			Rule:    "url",
			Message: fmt.Sprintf("%s must be a valid http or https URL", path),
		})
	}
}

func deref(fv reflect.Value) (reflect.Value, bool) {
	for fv.Kind() == reflect.Ptr || fv.Kind() == reflect.Interface {
		if fv.IsNil() {
			return reflect.Value{}, false
		}
		fv = fv.Elem()
	}
	return fv, true
}

func isEmpty(fv reflect.Value) bool {
	if !fv.IsValid() {
		return true
	}
	switch fv.Kind() {
	case reflect.String:
		return strings.TrimSpace(fv.String()) == ""
	case reflect.Ptr, reflect.Interface:
		return fv.IsNil()
	case reflect.Slice, reflect.Map:
		return fv.IsNil() || fv.Len() == 0
	case reflect.Array:
		return fv.Len() == 0
	default:
		return fv.IsZero()
	}
}

func parseJSONTag(tag string) (name string, hasName, skip bool) {
	if tag == "-" {
		return "", false, true
	}
	raw, _, _ := strings.Cut(tag, ",")
	if raw == "" {
		return "", false, false
	}
	return raw, true, false
}
