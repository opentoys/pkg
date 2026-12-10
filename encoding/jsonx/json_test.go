package jsonx_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/opentoys/pkg/encoding/jsonx"
)

func TestRemoveComment(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		want        any
	}{
		{"comments and trailing commas", "{\n // line\n \"n\": 1, /* block\n */ \"a\": [true, null,],\n}", map[string]any{"n": float64(1), "a": []any{true, nil}}},
		{"comments in strings", `{"url":"https://example/x/*keep*/", "quote":"a\\\"//b",}`, map[string]any{"url": "https://example/x/*keep*/", "quote": `a\"//b`}},
		{"nested", `[1, {"x": "//",},]`, []any{float64(1), map[string]any{"x": "//"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := jsonx.RemoveComment([]byte(tc.input))
			var got any
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("%q: %v", out, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("%#v want %#v", got, tc.want)
			}
		})
	}
	for _, src := range [][]byte{nil, {}, []byte("/"), []byte("//"), []byte("/* */"), []byte("\"\\\"\"")} {
		_ = jsonx.RemoveComment(src)
	}
}

func TestJSONHelpers(t *testing.T) {
	if got := jsonx.Stringify(map[string]int{"a": 1}); got != `{"a":1}` {
		t.Fatal(got)
	}
	if got := jsonx.Stringify(make(chan int)); got != "" {
		t.Fatal(got)
	}
	var v map[string]int
	if err := jsonx.Unmarshal([]byte(`{"n":2}`), &v); err != nil || v["n"] != 2 {
		t.Fatal(v, err)
	}
	if _, err := jsonx.Marshal(make(chan int)); err == nil {
		t.Fatal("expected marshal error")
	}
	if err := jsonx.Unmarshal([]byte(`{`), &v); err == nil {
		t.Fatal("expected unmarshal error")
	}
}

func TestRemoveCommentPreservesInputAndOffsets(t *testing.T) {
	for _, text := range []string{"", "/", "//tail", "/*", "/*tail", "/*\n\tend", "{\"x\":1, /* trailing */}", "\"abc\\\"//still string\""} {
		src := []byte(text)
		original := append([]byte(nil), src...)
		got := jsonx.RemoveComment(src)
		if string(src) != string(original) {
			t.Fatalf("input mutated: %q", src)
		}
		if len(got) != len(src) {
			t.Errorf("%q: output length %d want %d", text, len(got), len(src))
		}
	}
}
