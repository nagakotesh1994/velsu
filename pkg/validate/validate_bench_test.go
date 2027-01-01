package validate

import (
	"reflect"
	"testing"
)

func BenchmarkCompiledValidation(b *testing.B) {
	type product struct {
		Name     string  `validate:"required,min=2,max=48"`
		ID       uint64  `validate:"min=1,max=18446744073709551615"`
		Price    float64 `validate:"min=0.01,max=9999.99"`
		Quantity int64   `validate:"min=1,max=999999"`
		Tax      int     `validate:"oneof=0 5 12 18"`
	}
	if err := CompileType(reflect.TypeFor[product]()); err != nil {
		b.Fatal(err)
	}
	p := &product{"Pen", 42, 1.50, 3, 18}
	b.ReportAllocs()
	for b.Loop() {
		if err := Validate(p); err != nil {
			b.Fatal(err)
		}
	}
}
