package slicex

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"testing"
)

func TestAt(t *testing.T) {
	for range 100 {
		n := rand.IntN(20)
		fmt.Println(n-10, string(At([]byte("123512731523"), n-10)))
	}
}

func TestReduce(t *testing.T) {
	nums := []int{1, 2, 3, 4}
	fmt.Println(Reduce(nums, "", func(acc string, cur int, index int) string {
		return acc + strconv.Itoa(cur)
	}))
}
