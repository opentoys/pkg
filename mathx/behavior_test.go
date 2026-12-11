package mathx

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestMinMax(t *testing.T) {
	if Min[int]() != 0 || Max[int]() != 0 {
		t.Fatal("empty input must return zero")
	}
	if Min(5) != 5 || Max(5) != 5 {
		t.Fatal("single input changed")
	}
	if Min(3, -7, 3, 9) != -7 || Max(3, -7, 3, 9) != 9 {
		t.Fatal("incorrect integer bounds")
	}
	if Min("z", "a", "m") != "a" || Max("z", "a", "m") != "z" {
		t.Fatal("incorrect string bounds")
	}
	if Min(-1.5, 2.5, 0.0) != -1.5 || Max(-1.5, 2.5, 0.0) != 2.5 {
		t.Fatal("incorrect float bounds")
	}
}

func TestCovert(t *testing.T) {
	tests := []struct {
		name, input, from, to, want string
		invalid                     bool
	}{
		{"same base", "123", "0123456789", "0123456789", "123", false},
		{"binary to decimal", "101010", "01", ConvertBase10, "42", false},
		{"decimal to binary", "42", ConvertBase10, "01", "101010", false},
		{"zero", "0", ConvertBase10, "01", "0", false},
		{"hex to binary", "ff", "0123456789abcdef", "01", "11111111", false},
		{"unicode digits", "壹零壹", "零壹", ConvertBase10, "5", false},
		{"large integer", "18446744073709551616", ConvertBase10, "01", "10000000000000000000000000000000000000000000000000000000000000000", false},
		{"invalid digit", "102", "01", ConvertBase10, "", true},
		{"negative value", "-1", ConvertBase10, "01", "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Covert(tc.input, tc.from, tc.to)
			if (err != nil) != tc.invalid || got != tc.want {
				t.Fatalf("got %q, %v; want %q, invalid=%v", got, err, tc.want, tc.invalid)
			}
		})
	}
}

func TestRandomBoundaries(t *testing.T) {
	if Random("abc", 0) != "" || Random("abc", -1) != "" || Random("", 0) != "" {
		t.Fatal("nonpositive length should be empty")
	}
	if got := Random("界", 20); got != strings.Repeat("界", 20) {
		t.Fatalf("single-rune alphabet: %q", got)
	}
	got := Random("a界", 256)
	if utf8.RuneCountInString(got) != 256 {
		t.Fatalf("wrong rune count: %d", utf8.RuneCountInString(got))
	}
	for _, r := range got {
		if r != 'a' && r != '界' {
			t.Fatalf("unexpected rune: %q", r)
		}
	}
	if got := Randoms(0); len(got) != 0 {
		t.Fatalf("zero bytes: %v", got)
	}
	if got := Randoms(64); len(got) != 64 {
		t.Fatalf("length=%d", len(got))
	}
}
