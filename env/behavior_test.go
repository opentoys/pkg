package env

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
)

func TestParseBoundaries(t *testing.T) {
	input := "# whole comment\n\nexport HOST=example.com\r\nTOKEN=a=b=c\nHASH=abc#123\nTRAIL=value # comment\nSINGLE='a # b' # comment\nDOUBLE=\"a # b\" # comment\nEMPTY=\nDUP=one\nDUP=two\ninvalid line\n"
	got := map[string]string{}
	Parse([]byte(input), func(k, v string) { got[k] = v })
	want := map[string]string{"HOST": "example.com", "TOKEN": "a=b=c", "HASH": "abc#123", "TRAIL": "value", "SINGLE": "a # b", "DOUBLE": "a # b", "EMPTY": "", "DUP": "two"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v want %#v", got, want)
	}
	count := 0
	Parse(nil, func(string, string) { count++ })
	if count != 0 {
		t.Fatal(count)
	}
}

func TestLoadFilesAndErrors(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "first")
	second := filepath.Join(dir, "second")
	empty := filepath.Join(dir, "empty")
	for name, data := range map[string]string{first: "A=one\n", second: "A=two\nB=three\n", empty: ""} {
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got := map[string]string{}
	if err := Load(func(k, v string) { got[k] = v }, first, empty, second); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, map[string]string{"A": "two", "B": "three"}) {
		t.Fatal(got)
	}
	if err := Load(func(string, string) {}, filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if err := Load(func(string, string) {}, dir); err == nil {
		t.Fatal("expected directory read error")
	}
	if err := Load(func(string, string) {}); err != nil {
		t.Fatal(err)
	}
}

func TestDecodeSourcesAndTypes(t *testing.T) {
	t.Setenv("ENV_TEST_HOST", "system")
	t.Setenv("ENV_TEST_PORT", "12")
	t.Setenv("ENV_TEST_FLAG", "")
	t.Setenv("ENV_TEST_FALLBACK", "")
	type config struct {
		Host     string  `env:"ENV_TEST_HOST"`
		Port     uint16  `env:"ENV_TEST_PORT"`
		Flag     bool    `env:"ENV_TEST_FLAG,true"`
		Fraction float32 `env:"ENV_TEST_FRACTION"`
		Default  string  `env:"ENV_TEST_FALLBACK,fallback"`
		Ignored  string  `env:"-"`
		private  string  `env:"ENV_TEST_HOST"`
	}
	var got config
	err := Decode([]byte("ENV_TEST_HOST=file\nENV_TEST_FRACTION=1.5\n"), &got)
	if err != nil || got.Host != "file" || got.Port != 12 || !got.Flag || got.Fraction != 1.5 || got.Default != "fallback" || got.Ignored != "" || got.private != "" {
		t.Fatal(got, err)
	}
}

func TestDecodeNumericBounds(t *testing.T) {
	tests := []struct {
		name, input string
		dest        any
		want        any
		invalid     bool
	}{
		{"int8 max", "127", new(int8), int8(127), false}, {"int8 min", "-128", new(int8), int8(-128), false},
		{"int8 overflow", "128", new(int8), nil, true}, {"int8 underflow", "-129", new(int8), nil, true},
		{"uint8 max", "255", new(uint8), uint8(255), false}, {"uint8 overflow", "256", new(uint8), nil, true}, {"uint negative", "-1", new(uint8), nil, true},
		{"float32", "1.5", new(float32), float32(1.5), false}, {"float32 overflow", "1e39", new(float32), nil, true},
		{"bad bool", "not-bool", new(bool), nil, true}, {"bad int", "1.5", new(int), nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			field := reflect.ValueOf(tc.dest).Elem()
			err := setFieldValue(field, tc.input)
			if tc.invalid {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil || !reflect.DeepEqual(field.Interface(), tc.want) {
				t.Fatal(field.Interface(), err)
			}
		})
	}
}

func TestDecodeInvalidDestinationsAndFiles(t *testing.T) {
	var nilConfig *struct{ A string }
	for _, v := range []any{nil, struct{}{}, nilConfig, new(int)} {
		if err := Decode(nil, v); err == nil {
			t.Fatalf("accepted %T", v)
		}
	}
	var cfg struct{ A string }
	if err := Decodefile(&cfg, filepath.Join(t.TempDir(), "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	dir := t.TempDir()
	a := filepath.Join(dir, "a")
	b := filepath.Join(dir, "b")
	if err := os.WriteFile(a, []byte("A=first\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("A=second\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Decodefile(&cfg, a, b); err != nil || cfg.A != "second" {
		t.Fatal(cfg, err)
	}
}

func TestDecodePublicNumericErrors(t *testing.T) {
	cases := []struct {
		name, content string
		dest          any
	}{
		{"signed overflow", "ENV_TEST_N=128", &struct {
			N int8 `env:"ENV_TEST_N"`
		}{N: 3}},
		{"unsigned overflow", "ENV_TEST_N=256", &struct {
			N uint8 `env:"ENV_TEST_N"`
		}{N: 3}},
		{"float overflow", "ENV_TEST_N=1e39", &struct {
			N float32 `env:"ENV_TEST_N"`
		}{N: 3}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Decode([]byte(tc.content), tc.dest)
			if !errors.Is(err, strconv.ErrRange) {
				t.Fatal(err)
			}
			if got := reflect.ValueOf(tc.dest).Elem().Field(0).Interface(); fmt.Sprint(got) != "3" {
				t.Fatal(got)
			}
		})
	}
}

func TestDecodeNamesDefaultsAndEmptyValues(t *testing.T) {
	t.Setenv("MAX_RETRIES", "")
	t.Setenv("ENV_TEST_EMPTY", "environment")
	t.Setenv("ENV_TEST_DISABLED", "")
	var cfg struct {
		MaxRetries int
		Value      string `env:",default"`
		Empty      string `env:"ENV_TEST_EMPTY,fallback"`
		Disabled   bool   `env:"ENV_TEST_DISABLED,true"`
	}
	err := Decode([]byte("MAX_RETRIES=7\nENV_TEST_EMPTY=\nENV_TEST_DISABLED=false\n"), &cfg)
	if err != nil || cfg.MaxRetries != 7 || cfg.Value != "default" || cfg.Empty != "environment" || cfg.Disabled {
		t.Fatal(cfg, err)
	}
}
