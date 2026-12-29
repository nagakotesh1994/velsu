package validate

import (
	"errors"
	"net/http"
	"testing"

	"github.com/nagakotesh1994/velsu/pkg/response"
)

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
