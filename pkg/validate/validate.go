// Package validate provides a zero-dependency struct-tag validator that produces
// RFC 9457 Problem Details (422 Unprocessable Entity) errors with field details.
package validate

import (
	"fmt"
	"net/mail"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/nagakotesh1994/velsu/pkg/response"
)

// FieldError describes a single validation failure.
type FieldError = response.FieldError

// Validate checks v against its `validate` struct tags.
// It returns nil when valid, or an RFC 9457 *response.ProblemError with HTTP 422
// and structured per-field errors when invalid.
func Validate(v any) error {
	errs := Struct(v)
	if len(errs) == 0 {
		return nil
	}
	return response.NewValidationError(errs)
}

// Struct validates a struct (or pointer to struct) and returns all collected
// field errors. Non-struct inputs produce no errors.
func Struct(v any) []FieldError {
	if v == nil {
		return nil
	}
	rv := reflect.ValueOf(v)
	visited := make(map[uintptr]bool)
	var errs []FieldError
	validateValue(rv, "", visited, &errs)
	return errs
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

	if rv.Kind() != reflect.Struct {
		return
	}

	rt := rv.Type()
	for i := 0; i < rt.NumField(); i++ {
		field := rt.Field(i)
		if !field.IsExported() {
			continue
		}

		jsonName, hasJSONName, skip := parseJSONTag(field.Tag.Get("json"))
		if skip {
			continue
		}

		fv := rv.Field(i)
		tag := field.Tag.Get("validate")

		// Anonymous embedded struct fields flatten into the parent JSON object
		// unless explicitly given a JSON field name.
		if field.Anonymous && !hasJSONName {
			if tag != "" {
				applyTagRules(fv, field.Name, tag, errs)
			}
			validateValue(fv, prefix, visited, errs)
			continue
		}

		name := field.Name
		if jsonName != "" {
			name = jsonName
		}
		path := name
		if prefix != "" {
			path = prefix + "." + name
		}

		if tag != "" {
			skipNested := applyTagRules(fv, path, tag, errs)
			if skipNested {
				continue
			}
		}

		// Recurse into nested structs and slices/arrays of structs.
		switch fv.Kind() {
		case reflect.Struct:
			validateValue(fv, path, visited, errs)
		case reflect.Ptr, reflect.Interface:
			if !fv.IsNil() {
				elem := fv.Elem()
				if elem.Kind() == reflect.Struct || elem.Kind() == reflect.Ptr || elem.Kind() == reflect.Slice || elem.Kind() == reflect.Array {
					validateValue(fv, path, visited, errs)
				}
			}
		case reflect.Slice, reflect.Array:
			for idx := 0; idx < fv.Len(); idx++ {
				elemPath := fmt.Sprintf("%s[%d]", path, idx)
				validateValue(fv.Index(idx), elemPath, visited, errs)
			}
		}
	}
}

// applyTagRules evaluates comma-separated validate rules on fv and returns true
// if `omitempty` matched an empty value (so remaining rules and nesting are skipped).
func applyTagRules(fv reflect.Value, path, tag string, errs *[]FieldError) bool {
	rules := strings.Split(tag, ",")
	for _, raw := range rules {
		rule := strings.TrimSpace(raw)
		if rule == "" {
			continue
		}

		name, param, _ := strings.Cut(rule, "=")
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
			checkOneOf(fv, path, param, errs)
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

	bound, err := strconv.ParseFloat(param, 64)
	if err != nil {
		*errs = append(*errs, FieldError{
			Field:   path,
			Rule:    rule,
			Message: fmt.Sprintf("invalid %s parameter %q", rule, param),
		})
		return
	}

	isMin := rule == "min"
	switch v.Kind() {
	case reflect.String:
		n := float64(utf8.RuneCountInString(v.String()))
		if (isMin && n < bound) || (!isMin && n > bound) {
			op := "at least"
			if !isMin {
				op = "at most"
			}
			*errs = append(*errs, FieldError{
				Field:   path,
				Rule:    rule,
				Message: fmt.Sprintf("%s must be %s %s characters", path, op, param),
			})
		}
	case reflect.Slice, reflect.Array, reflect.Map:
		n := float64(v.Len())
		if (isMin && n < bound) || (!isMin && n > bound) {
			op := "at least"
			if !isMin {
				op = "at most"
			}
			*errs = append(*errs, FieldError{
				Field:   path,
				Rule:    rule,
				Message: fmt.Sprintf("%s must contain %s %s items", path, op, param),
			})
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n := float64(v.Int())
		if (isMin && n < bound) || (!isMin && n > bound) {
			op := "at least"
			if !isMin {
				op = "at most"
			}
			*errs = append(*errs, FieldError{
				Field:   path,
				Rule:    rule,
				Message: fmt.Sprintf("%s must be %s %s", path, op, param),
			})
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		n := float64(v.Uint())
		if (isMin && n < bound) || (!isMin && n > bound) {
			op := "at least"
			if !isMin {
				op = "at most"
			}
			*errs = append(*errs, FieldError{
				Field:   path,
				Rule:    rule,
				Message: fmt.Sprintf("%s must be %s %s", path, op, param),
			})
		}
	case reflect.Float32, reflect.Float64:
		n := v.Float()
		if (isMin && n < bound) || (!isMin && n > bound) {
			op := "at least"
			if !isMin {
				op = "at most"
			}
			*errs = append(*errs, FieldError{
				Field:   path,
				Rule:    rule,
				Message: fmt.Sprintf("%s must be %s %s", path, op, param),
			})
		}
	}
}

func checkOneOf(fv reflect.Value, path, param string, errs *[]FieldError) {
	v, ok := deref(fv)
	if !ok {
		return
	}

	allowed := strings.Fields(param)
	if len(allowed) == 0 {
		*errs = append(*errs, FieldError{
			Field:   path,
			Rule:    "oneof",
			Message: fmt.Sprintf("invalid oneof parameter %q", param),
		})
		return
	}

	var got string
	switch v.Kind() {
	case reflect.String:
		got = v.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		got = strconv.FormatInt(v.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		got = strconv.FormatUint(v.Uint(), 10)
	case reflect.Float32, reflect.Float64:
		got = strconv.FormatFloat(v.Float(), 'f', -1, 64)
	default:
		return
	}

	if !slices.Contains(allowed, got) {
		*errs = append(*errs, FieldError{
			Field:   path,
			Rule:    "oneof",
			Message: fmt.Sprintf("%s must be one of [%s]", path, strings.Join(allowed, ", ")),
		})
	}
}

func checkEmail(fv reflect.Value, path string, errs *[]FieldError) {
	v, ok := deref(fv)
	if !ok || v.Kind() != reflect.String {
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
	if !ok || v.Kind() != reflect.String {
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
