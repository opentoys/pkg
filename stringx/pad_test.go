package stringx_test

import (
	"fmt"
	"testing"

	"github.com/opentoys/pkg/stringx"
)

func TestPadLeft(t *testing.T) {
	tests := []struct {
		name string // description of this test case
		// Named input parameters for target function.
		s    string
		pad  string
		n    int
		want string
	}{
		{name: "standard single character padding", s: "5", pad: "0", n: 3, want: "005"},
		{name: "target length equals current length", s: "123", pad: "0", n: 3, want: "123"},
		{name: "target length smaller than current length", s: "12345", pad: "0", n: 3, want: "12345"},
		{name: "negative or zero target length", s: "abc", pad: "0", n: -2, want: "abc"},
		{name: "empty source string", s: "", pad: "*", n: 4, want: "****"},
		{name: "multi-character pad exact repeat", s: "foo", pad: "ab", n: 7, want: "ababfoo"},
		{name: "multi-character pad truncated to fit exact length", s: "foo", pad: "12345", n: 6, want: "123foo"},
		{name: "empty pad string returns original string", s: "abc", pad: "", n: 6, want: "abc"},
		{name: "utf-8 multibyte source and pad characters", s: "世界", pad: "🚀", n: 5, want: "🚀🚀🚀世界"},
		{name: "utf-8 multibyte pad truncation", s: "Go", pad: "你好啊", n: 6, want: "你好啊你Go"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stringx.PadLeft(tt.s, tt.pad, tt.n)
			if got != tt.want {
				fmt.Println(tt.pad, []rune(tt.pad))
				t.Errorf("PadLeft() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPadRight(t *testing.T) {
	tests := []struct {
		name string // description of this test case
		// Named input parameters for target function.
		s    string
		pad  string
		n    int
		want string
	}{
		{name: "standard single character padding", s: "5", pad: "0", n: 3, want: "500"},
		{name: "target length equals current length", s: "123", pad: "0", n: 3, want: "123"},
		{name: "target length smaller than current length", s: "12345", pad: "0", n: 3, want: "12345"},
		{name: "negative or zero target length", s: "abc", pad: "0", n: 0, want: "abc"},
		{name: "empty source string", s: "", pad: "*", n: 4, want: "****"},
		{name: "multi-character pad exact repeat", s: "foo", pad: "ab", n: 7, want: "fooabab"},
		{name: "multi-character pad truncated to fit exact length", s: "foo", pad: "12345", n: 6, want: "foo123"},
		{name: "empty pad string returns original string", s: "abc", pad: "", n: 6, want: "abc"},
		{name: "utf-8 multibyte source and pad characters", s: "世界", pad: "🚀", n: 5, want: "世界🚀🚀🚀"},
		{name: "utf-8 multibyte pad truncation", s: "Go", pad: "你好啊", n: 6, want: "Go你好啊你"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stringx.PadRight(tt.s, tt.pad, tt.n)
			if got != tt.want {
				t.Errorf("PadRight(%q, %q, %d) = %q, want %q", tt.s, tt.pad, tt.n, got, tt.want)
			}
		})
	}
}
