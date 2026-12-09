package uuid

import (
	"fmt"
	"testing"
)

func TestNew(t *testing.T) {
	for range 100 {
		fmt.Println(NewShortString())
	}
}

func BenchmarkNew(t *testing.B) {
	for i := 0; i < t.N; i++ {
		NewString()
	}
}

func BenchmarkNewv7(t *testing.B) {
	for i := 0; i < t.N; i++ {
		NewString()
	}
}
