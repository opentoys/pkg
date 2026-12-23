package stringx

import (
	"math"
	"slices"
	"testing"
)

func TestReverse(t *testing.T) {
	tests := []struct {
		name string // description of this test case
		// Named input parameters for target function.
		s    string
		want string
	}{
		{name: "empty string", s: "", want: ""},
		{name: "single ascii character", s: "a", want: "a"},
		{name: "single chinese character", s: "中", want: "中"},
		{name: "pure ascii string", s: "hello", want: "olleh"},
		{name: "palindrome string", s: "madam", want: "madam"},
		{name: "pure chinese string", s: "你好世界", want: "界世好你"},
		{name: "mixed ascii, chinese and punctuation", s: "Hello, 世界! 123", want: "321 !界世 ,olleH"},
		{name: "whitespace and control characters", s: "  a\tb\nc  ", want: "  c\nb\ta  "},
		{name: "single codepoint emojis", s: "🚀🔥🎉", want: "🎉🔥🚀"},
		{name: "invalid utf-8 bytes replaced with RuneError", s: string([]byte{0xff, 'a', 'b'}), want: "ba\ufffd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Reverse(tt.s)
			if got != tt.want {
				t.Errorf("Reverse(%q) = %q, want %q", tt.s, got, tt.want)
			}
		})
	}
}

func TestEqual(t *testing.T) {
	tests := []struct {
		name string // description of this test case
		// Named input parameters for target function.
		x    string
		y    string
		want bool
	}{
		{name: "both empty strings", x: "", y: "", want: true},
		{name: "one empty and one non-empty", x: "", y: "secret", want: false},
		{name: "different lengths with matching prefix", x: "secret_token", y: "secret_token_123", want: false},
		{name: "equal ascii strings", x: "my-super-secret-api-key-2026", y: "my-super-secret-api-key-2026", want: true},
		{name: "differ at first byte", x: "Xecret_token", y: "secret_token", want: false},
		{name: "differ at middle byte", x: "secret_Xoken", y: "secret_token", want: false},
		{name: "differ at last byte", x: "secret_tokeX", y: "secret_token", want: false},
		{name: "single bit difference (case sensitivity)", x: "secret_token", y: "Secret_token"}, // 's' (0x73) vs 'S' (0x53), 仅相差 1 个 bitwant: false,
		{name: "equal utf-8 multibyte strings", x: "密码校验_🔑", y: "密码校验_🔑", want: true},
		{name: "differ in utf-8 multibyte character", x: "密码校验_🔑", y: "密码校验_🔒", want: false},
		{name: "binary data with null bytes", x: "abc\x00def", y: "abc\x00deg", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Equal(tt.x, tt.y)
			if got != tt.want {
				t.Errorf("Equal(%q, %q) = %v, want %v", tt.x, tt.y, got, tt.want)
			}
		})
	}
}

func TestSplit(t *testing.T) {
	tests := []struct {
		name string // description of this test case
		// Named input parameters for target function.
		s    string
		sep  string
		want []string
	}{
		{name: "standard comma separated", s: "a,b,c", sep: ",", want: []string{"a", "b", "c"}},
		{name: "multi-character separator", s: "foo::bar::baz", sep: "::", want: []string{"foo", "bar", "baz"}},
		{name: "separator not found", s: "hello world", sep: ",", want: []string{"hello world"}},
		{name: "empty input string with non-empty separator", s: "", sep: ",", want: []string{}}, // 着重处理这个，空字符串返回空数组
		{name: "leading and trailing separators", s: ",a,b,", sep: ",", want: []string{"", "a", "b", ""}},
		{name: "consecutive separators", s: "a,,b", sep: ",", want: []string{"a", "", "b"}},
		{name: "input equals separator", s: ",", sep: ",", want: []string{"", ""}},
		{name: "empty separator splits into UTF-8 characters", s: "a中🚀", sep: "", want: []string{"a", "中", "🚀"}},
		{name: "both input and separator are empty", s: "", sep: "", want: []string{}},
		{name: "unicode separator", s: "苹果、香蕉、橘子", sep: "、", want: []string{"苹果", "香蕉", "橘子"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Split(tt.s, tt.sep)
			if !slices.Equal(got, tt.want) {
				t.Errorf("Split(%q, %q) = %#v, want %#v", tt.s, tt.sep, got, tt.want)
			}
		})
	}
}

func TestUtf8Length(t *testing.T) {
	tests := []struct {
		name string // description of this test case
		// Named input parameters for target function.
		s    string
		want int
	}{
		{name: "empty string", s: "", want: 0},
		{name: "pure ascii characters (1-byte)", s: "Hello, World!", want: 13},
		{name: "whitespace and control characters", s: " \t\n\r\x00", want: 5},
		{name: "2-byte utf-8 characters (latin extended / cyrillic)", s: "café Привет", want: 11}, // c,a,f,é(2B),space(1B),П,р,и,в,е,т(各2B) -> 共 11 个字符want: 11,
		{name: "3-byte utf-8 characters (chinese / japanese)", s: "你好世界こんにちは", want: 9},
		{name: "4-byte utf-8 characters (emojis)", s: "🚀🔥🎉👍", want: 4},
		{name: "mixed 1, 2, 3, and 4-byte characters", s: "Aé中🚀", want: 4},                                      // 1 + 1 + 1 + 1 = 4 个字符 (共 1+2+3+4 = 10 字节)want: 4,
		{name: "invalid utf-8 bytes counted as replacement runes", s: string([]byte{0xff, 0xfe, 'a'}), want: 3}, // 每个非法字节在标准 UTF-8 计数中算作 1 个 RuneErrorwant: 3,

	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Utf8Length(tt.s)
			if got != tt.want {
				t.Errorf("Utf8Length(%q) = %d, want %d", tt.s, got, tt.want)
			}
		})
	}
}

func TestToFixed(t *testing.T) {
	tests := []struct {
		name string // description of this test case
		// Named input parameters for target function.
		value  float64
		digits int
		want   string
	}{
		{name: "zero digits rounds to integer", value: 3.6, digits: 0, want: "4"},
		{name: "standard rounding up", value: 3.14159, digits: 2, want: "3.14"},
		{name: "standard rounding up at 5", value: 2.346, digits: 2, want: "2.35"},
		{name: "padding trailing zeros for integer", value: 5, digits: 3, want: "5.000"},
		{name: "padding trailing zeros for short decimal", value: 1.2, digits: 4, want: "1.2000"},
		{name: "zero value with multiple digits", value: 0, digits: 2, want: "0.00"},
		{name: "negative float rounding", value: -12.346, digits: 2, want: "-12.35"},
		{name: "negative small number rounding to zero", value: -0.001, digits: 2, want: "-0.00"}, // 注意：部分实现可能会消除负号返回 "0.00"，需根据具体实现调整
		{name: "large number avoids scientific notation", value: 1e20, digits: 2, want: "100000000000000000000.00"},
		{name: "NaN value", value: math.NaN(), digits: 2, want: "NaN"},
		{name: "positive infinity", value: math.Inf(1), digits: 2, want: "Infinity"},
		{name: "negative infinity", value: math.Inf(-1), digits: 2, want: "-Infinity"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ToFixed(tt.value, tt.digits)
			if got != tt.want {
				t.Errorf("ToFixed() = %v, want %v", got, tt.want)
			}
		})
	}
}
