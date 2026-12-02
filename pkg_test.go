package pkg

import "testing"

func TestIs(t *testing.T) {
	Isok(1 == 2, func() int { return 1 }, func() int { return 2 })
}
