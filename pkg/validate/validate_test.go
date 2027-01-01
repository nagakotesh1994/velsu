package validate

import (
	"errors"
	"math"
	"net/http"
	"reflect"
	"testing"

	"github.com/nagakotesh1994/velsu/pkg/response"
)

func TestNumericOneOf(t *testing.T) {
	type input struct {
		F float64 `validate:"oneof=1.0 2e1"`
		G float32 `validate:"oneof=0.1"`
		I int     `validate:"oneof=+1"`
		U uint64  `validate:"oneof=01 18446744073709551615"`
	}
	for _, v := range []input{{1, .1, 1, 1}, {20, .1, 1, math.MaxUint64}} {
		if errs := Struct(v); len(errs) != 0 {
			t.Errorf("valid numeric choices rejected: %v", errs)
		}
	}
	if errs := Struct(input{2, .2, 2, 2}); len(errs) != 4 {
		t.Fatalf("expected four invalid choices, got %v", errs)
	}
}

func TestCompiledPlans(t *testing.T) {
	type node struct {
		State string `json:"state" validate:"oneof=open closed"`
		Child *node `json:"child"`
	}
	for range 8 {
		t.Run("parallel", func(t *testing.T) {
			t.Parallel()
			if err := CompileType(reflect.TypeFor[node]()); err != nil {
				t.Fatal(err)
			}
			errs := Struct(node{State: "open", Child: &node{State: "bad"}})
			if len(errs) != 1 || errs[0].Field != "child.state" {
				t.Fatalf("unexpected errors: %v", errs)
			}
		})
	}
}

func TestValidateRules(t *testing.T) {
	type sample struct {
		Name     string   `json:"name" validate:"required,min=2,max=10"`
		Age      int      `json:"age" validate:"omitempty,min=18,max=120"`
		Score    float64  `json:"score" validate:"omitempty,min=0,max=100"`
		Role     string   `json:"role" validate:"omitempty,oneof=admin user guest"`
		Email    string   `json:"email" validate:"omitempty,email"`
		Website  string   `json:"website" validate:"omitempty,url"`
		Tags     []string `json:"tags" validate:"omitempty,min=1,max=3"`
		Optional *string  `json:"optional" validate:"omitempty,min=3"`
		Ignored  string   `json:"-" validate:"required"`
	}

	validOpt := "abc"
	shortOpt := "a"

	tests := []struct {
		name      string
		in        sample
		wantErrs  int
		wantField string
		wantRule  string
	}{
		{
			name: "all valid including ignored empty field",
			in: sample{
				Name:     "Vel",
				Age:      25,
				Score:    99.5,
				Role:     "admin",
				Email:    "dev@example.com",
				Website:  "https://velsu.dev/docs",
				Tags:     []string{"go"},
				Optional: &validOpt,
			},
			wantErrs: 0,
		},
		{
			name:      "blank required string fails",
			in:        sample{Name: "   "},
			wantErrs:  1,
			wantField: "name",
			wantRule:  "required",
		},
		{
			name:      "min string rune count fails",
			in:        sample{Name: "a"},
			wantErrs:  1,
			wantField: "name",
			wantRule:  "min",
		},
		{
			name:      "max string rune count fails",
			in:        sample{Name: "12345678901"},
			wantErrs:  1,
			wantField: "name",
			wantRule:  "max",
		},
		{
			name:      "numeric min fails",
			in:        sample{Name: "Vel", Age: 10},
			wantErrs:  1,
			wantField: "age",
			wantRule:  "min",
		},
		{
			name:      "float max fails",
			in:        sample{Name: "Vel", Score: 100.1},
			wantErrs:  1,
			wantField: "score",
			wantRule:  "max",
		},
		{
			name:      "oneof fails",
			in:        sample{Name: "Vel", Role: "superadmin"},
			wantErrs:  1,
			wantField: "role",
			wantRule:  "oneof",
		},
		{
			name:      "invalid email fails",
			in:        sample{Name: "Vel", Email: "not-an-email"},
			wantErrs:  1,
			wantField: "email",
			wantRule:  "email",
		},
		{
			name:      "email without domain dot fails",
			in:        sample{Name: "Vel", Email: "dev@localhost"},
			wantErrs:  1,
			wantField: "email",
			wantRule:  "email",
		},
		{
			name:      "invalid URL fails",
			in:        sample{Name: "Vel", Website: "ftp://example.com"},
			wantErrs:  1,
			wantField: "website",
			wantRule:  "url",
		},
		{
			name:      "slice max fails",
			in:        sample{Name: "Vel", Tags: []string{"a", "b", "c", "d"}},
			wantErrs:  1,
			wantField: "tags",
			wantRule:  "max",
		},
		{
			name:      "non-nil pointer validated",
			in:        sample{Name: "Vel", Optional: &shortOpt},
			wantErrs:  1,
			wantField: "optional",
			wantRule:  "min",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.in)
			if tc.wantErrs == 0 {
				if err != nil {
					t.Fatalf("expected nil error, got %v", err)
				}
				return
			}
			var pe *response.ProblemError
			if !errors.As(err, &pe) {
				t.Fatalf("expected *response.ProblemError, got %T (%v)", err, err)
			}
			if pe.Problem.Status != http.StatusUnprocessableEntity {
				t.Fatalf("got status %d, want 422", pe.Problem.Status)
			}
			if len(pe.Problem.Errors) != tc.wantErrs {
				t.Fatalf("got %d field errors (%+v), want %d", len(pe.Problem.Errors), pe.Problem.Errors, tc.wantErrs)
			}
			if pe.Problem.Errors[0].Field != tc.wantField || pe.Problem.Errors[0].Rule != tc.wantRule {
				t.Fatalf("got first error %+v, want field=%q rule=%q", pe.Problem.Errors[0], tc.wantField, tc.wantRule)
			}
		})
	}
}

func TestValidateNestedEmbeddedAndSlices(t *testing.T) {
	type Base struct {
		ID string `json:"id" validate:"required"`
	}
	type Address struct {
		City string `json:"city" validate:"required"`
	}
	type Item struct {
		Title string `json:"title" validate:"required,min=2"`
	}
	type Order struct {
		Base
		Address Address `json:"address"`
		Items   []Item  `json:"items" validate:"required,min=1"`
	}

	errs := Struct(&Order{
		Items: []Item{{Title: "x"}},
	})
	if len(errs) != 3 {
		t.Fatalf("got %d errors (%+v), want 3", len(errs), errs)
	}
	wantFields := map[string]bool{
		"id":             true,
		"address.city":   true,
		"items[0].title": true,
	}
	for _, e := range errs {
		if !wantFields[e.Field] {
			t.Fatalf("unexpected field error %+v", e)
		}
	}
}

func TestValidateCycleGuard(t *testing.T) {
	type Node struct {
		Name string `json:"name" validate:"required"`
		Next *Node  `json:"next"`
	}

	a := &Node{Name: "root"}
	b := &Node{Name: ""}
	a.Next = b
	b.Next = a

	errs := Struct(a)
	if len(errs) != 1 || errs[0].Field != "next.name" {
		t.Fatalf("expected single error on next.name, got %+v", errs)
	}
}

func TestRecursiveCollectionsAndSharedChildren(t *testing.T) {
	type item struct {
		Name string `json:"name" validate:"required"`
	}
	child := new(item)
	m := map[string]any{"first": child, "second": child}
	s := []any{m}
	m["loop"] = s
	errs := Struct(m)
	if len(errs) != 2 || errs[0].Field != "first.name" || errs[1].Field != "second.name" {
		t.Fatalf("expected both sibling errors exactly once, got %v", errs)
	}
}

func TestValidateUnicodeRuneLength(t *testing.T) {
	type msg struct {
		Text string `json:"text" validate:"min=2,max=4"`
	}
	if err := Validate(msg{Text: "वे"}); err != nil {
		t.Fatalf("expected 2-rune string to pass min=2, got %v", err)
	}
	if err := Validate(msg{Text: "वेलसू"}); err == nil {
		t.Fatal("expected 5-rune string to fail max=4")
	}
}

func TestValidateMalformedTagAndNil(t *testing.T) {
	if errs := Struct(nil); len(errs) != 0 {
		t.Fatalf("expected no errors for nil, got %+v", errs)
	}
	if errs := Struct("not a struct"); len(errs) != 0 {
		t.Fatalf("expected no errors for string, got %+v", errs)
	}

	type bad struct {
		Count int    `json:"count" validate:"min=abc"`
		Mode  string `json:"mode" validate:"oneof="`
	}
	errs := Struct(bad{Count: 1, Mode: "x"})
	if len(errs) != 2 {
		t.Fatalf("expected 2 errors for malformed tags, got %+v", errs)
	}
}

func TestValidateRootCollectionsAndMaps(t *testing.T) {
	type Item struct {
		Name string `json:"name" validate:"required,min=2"`
	}

	t.Run("root nil pointer rejected", func(t *testing.T) {
		var p *Item
		errs := Struct(p)
		if len(errs) != 1 || errs[0].Rule != "required" {
			t.Fatalf("expected required error for nil root pointer, got %+v", errs)
		}
	})

	t.Run("root slice validates every element", func(t *testing.T) {
		errs := Struct([]Item{{Name: "ok"}, {Name: "x"}, {Name: ""}})
		if len(errs) != 2 || errs[0].Field != "[1].name" || errs[1].Field != "[2].name" {
			t.Fatalf("unexpected root slice errors: %+v", errs)
		}
	})

	t.Run("root map validates values deterministically", func(t *testing.T) {
		errs := Struct(map[string]Item{
			"beta":  {Name: "b"},
			"alpha": {Name: ""},
		})
		if len(errs) != 2 || errs[0].Field != "alpha.name" || errs[1].Field != "beta.name" {
			t.Fatalf("unexpected root map errors: %+v", errs)
		}
	})

	t.Run("nested map values validated", func(t *testing.T) {
		type Wrapper struct {
			Items map[string]*Item `json:"items"`
		}
		errs := Struct(Wrapper{Items: map[string]*Item{"k1": {Name: "x"}}})
		if len(errs) != 1 || errs[0].Field != "items[k1].name" {
			t.Fatalf("unexpected nested map errors: %+v", errs)
		}
	})
}

func TestValidateExactIntegerBounds(t *testing.T) {
	type BigInts struct {
		// 9007199254740993 == 2^53 + 1; float64 rounds it down to 9007199254740992.
		SignedMax   int64  `json:"signed_max" validate:"max=9007199254740992"`
		SignedMin   int64  `json:"signed_min" validate:"min=9007199254740993"`
		UnsignedMax uint64 `json:"unsigned_max" validate:"max=18446744073709551614"`
		UnsignedMin uint64 `json:"unsigned_min" validate:"min=18446744073709551615"`
	}

	errs := Struct(BigInts{
		SignedMax:   9007199254740993,
		SignedMin:   9007199254740992,
		UnsignedMax: math.MaxUint64,
		UnsignedMin: math.MaxUint64 - 1,
	})
	if len(errs) != 4 {
		t.Fatalf("expected all 4 exact int64/uint64 boundary violations, got %d: %+v", len(errs), errs)
	}
}

func TestCompileTypeRejectsIncompatibleTags(t *testing.T) {
	tests := []struct {
		name string
		typ  reflect.Type
	}{
		{name: "email on int", typ: reflect.TypeOf(struct{ N int `validate:"email"` }{})},
		{name: "url on bool", typ: reflect.TypeOf(struct{ B bool `validate:"url"` }{})},
		{name: "min on bool", typ: reflect.TypeOf(struct{ B bool `validate:"min=1"` }{})},
		{name: "oneof on slice", typ: reflect.TypeOf(struct{ S []string `validate:"oneof=a b"` }{})},
		{name: "float bound on int64", typ: reflect.TypeOf(struct{ N int64 `validate:"min=1.5"` }{})},
		{name: "unknown rule", typ: reflect.TypeOf(struct{ S string `validate:"bogus"` }{})},
		{name: "incompatible tag inside root slice", typ: reflect.TypeOf([]struct{ N int `validate:"email"` }{})},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := CompileType(tc.typ); err == nil {
				t.Fatalf("expected CompileType to fail for %s", tc.name)
			}
		})
	}
}
