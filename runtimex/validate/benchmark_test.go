package validate

import "testing"

func BenchmarkValidate(b *testing.B) {
	type input struct {
		Name string `validate:"required,min=2,max=40"`
		Age  int    `validate:"gte=18,lt=100"`
		Role string `validate:"oneof=admin user"`
	}
	value := input{Name: "Alice", Age: 25, Role: "user"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if err := Validate(&value); err != nil {
			b.Fatal(err)
		}
	}
}
