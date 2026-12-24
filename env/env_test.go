package env

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/opentoys/pkg/runtimex"
	"github.com/opentoys/pkg/stringx"
)

func TestLoadMissingFile(t *testing.T) {
	Parsefile(func(string, string) {}, filepath.Join(t.TempDir(), "missing"))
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
		Value     string  `env:",asd1111"`
		Value2    *string `env:",asd1111"`
		OtherWill int
		Ts        time.Duration `env:",1m2s"`
		Arr       []string      `env:",2|4|3"`
		Data      *struct {
			App string `env:",asdasd"`
		}
		Brr enum `env:",1|2|3"`
	}
	if err := Decodefile(&config, path); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("%+v\n", config)
	fmt.Printf("%+v\n", config.Data)
	fmt.Printf("%+v\n", config.Brr)
	fmt.Printf("%+v\n", *config.Value2)
	if config.Password != "file-value" || config.Value != "asd1111" || config.OtherWill != 123 {
		t.Fatal(config)
	}
}

type enum []string

func (e *enum) UnmarshalText(s []byte) (err error) {
	*e = stringx.Split(runtimex.BytesToString(s), "|")
	return
}
