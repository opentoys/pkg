package structx

import (
	"fmt"
	"testing"
)

func TestXxx(t *testing.T) {
	ac := NewAC[int]()
	ac.Add("ext", 1)

	ac.Build()

	var s = "text"
	s = ac.ReplaceFunc(s, func(am AcMatch[int]) string {
		return ""
	})

	fmt.Println(s)
}
