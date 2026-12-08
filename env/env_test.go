package env

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadMissingFile(t *testing.T) {
	if err := Load(func(string, string) {}, filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected read error")
	}
}

func TestParseHashInValue(t *testing.T) {
	values := map[string]string{}
	Parse([]byte("PASSWORD=abc#123\nOTHER=value # comment\n"), func(k, v string) { values[k] = v })
	if values["PASSWORD"] != "abc#123" || values["OTHER"] != "value" {
		t.Fatalf("unexpected values: %v", values)
	}
}

func TestLoadEnv(t *testing.T) {
	var config struct {
		Password  string
		Value     string `env:",asd1111"`
		OtherWill int
	}
	e := Decode([]byte("PASSWORD=abc#123\nOTHER_WILL=123 # comment\n"), &config)
	fmt.Println(e, config)
}

func TestDecodefile(t *testing.T) {
	var config struct {
		Password  string
		Value     string `env:",asd1111"`
		OtherWill int
	}
	os.Setenv("OTHER_WILL", "123")
	e := Decodefile(&config, ".env")
	fmt.Println(e, config)
}
