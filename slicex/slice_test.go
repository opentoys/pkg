package slicex

import (
	"fmt"
	"math/rand/v2"
	"testing"
)

func TestAt(t *testing.T) {
	for range 100 {
		n := rand.IntN(20)
		fmt.Println(n-10, string(At([]byte("123512731523"), n-10)))
	}
}
