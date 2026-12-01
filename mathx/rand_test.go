package mathx

import (
	"fmt"
	"testing"

	"github.com/opentoys/pkg/encoding/base58"
)

func TestRandom(t *testing.T) {
	for range 100 {
		fmt.Println(Random("🌟深圳职场-关于午休期间占用会议室的温馨提示🌟", 6))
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
