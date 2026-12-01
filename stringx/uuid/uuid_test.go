package uuid

import (
	"fmt"
	"testing"
)

func TestNew(t *testing.T) {
	for range 100 {
		fmt.Println(New())
	}
}

func BenchmarkNew(t *testing.B) {
	for range 100 {
		fmt.Println(New())
	}
}
