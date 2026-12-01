package env

import (
	"path/filepath"
	"testing"
)

func TestLoadEnvMissingFile(t *testing.T) {
	if err := LoadEnv([]string{filepath.Join(t.TempDir(), "missing")}, func(string, string) {}); err == nil {
		t.Fatal("expected read error")
	}
}

func TestParseEnvHashInValue(t *testing.T) {
	values := map[string]string{}
	ParseEnv([]byte("PASSWORD=abc#123\nOTHER=value # comment\n"), func(k, v string) { values[k] = v })
	if values["PASSWORD"] != "abc#123" || values["OTHER"] != "value" {
		t.Fatalf("unexpected values: %v", values)
	}
}
