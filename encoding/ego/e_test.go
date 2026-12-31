package ego

import (
	"fmt"
	"testing"

	"github.com/opentoys/pkg/mathx"
)

func TestXxx(t *testing.T) {
	e := New(FuncMap{
		"add": func(args []Value) (v Value, e error) {
			var a int64
			for _, av := range args {
				n, _ := av.Int64()
				a += n
			}
			v = Int64Value(a)
			return
		},
		"adds": func(args ...int) (n int) { return mathx.Sum(args...) },
	})
	err := e.Parse("name", "<h1><%= Title %></h1><s><%= adds(Args...) %></s><%= 10 | add(100, $, 10) %>")
	fmt.Println(err)

	var data = struct {
		Title string
		Args  []int
	}{"asdasd", []int{1, 2, 4}}

	s, err := e.RenderString("name", data)
	fmt.Println(s, err)
}
