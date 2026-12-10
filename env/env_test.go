package env

import (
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
	t.Setenv("PASSWORD", "")
	t.Setenv("OTHER_WILL", "")
	var config struct {
		Password  string
		Value     string `env:",asd1111"`
		OtherWill int
	}
	if err := Decode([]byte("PASSWORD=abc#123\nOTHER_WILL=123 # comment\n"), &config); err != nil {
		t.Fatal(err)
	}
	if config.Password != "abc#123" || config.Value != "asd1111" || config.OtherWill != 123 {
		t.Fatal(config)
	}
}

func TestDecodefile(t *testing.T) {
	t.Setenv("PASSWORD", "")
	t.Setenv("OTHER_WILL", "123")
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("PASSWORD=file-value\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var config struct {
		Password  string
		Value     string `env:",asd1111"`
		OtherWill int
	}
	if err := Decodefile(&config, path); err != nil {
		t.Fatal(err)
	}
	if config.Password != "file-value" || config.Value != "asd1111" || config.OtherWill != 123 {
		t.Fatal(config)
	}
}
