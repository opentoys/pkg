package mathx

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/opentoys/pkg/encoding/base58"
)

func TestRandom(t *testing.T) {
	for range 100 {
		fmt.Println(Random("ABCDEFGHIJKLMNOPQRSTUVWXYZ234567", 8*8))
	}
}

func BenchmarkRandom(t *testing.B) {
	for i := 0; i < t.N; i++ {
		Random(ConvertBase10, 6)
	}
}

func TestRandoms(t *testing.T) {
	for range 100 {
		buf := Randoms(16)
		fmt.Println(buf, base58.StdEncoding.EncodeToString(buf))
	}
}

func TestIntn(t *testing.T) {
	for range 10 {
		fmt.Println(Intn(10), rand.Intn(10))
	}
}
