package logx

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"testing"
)

func TestXxx(t *testing.T) {
	log := slog.New(New(os.Stdout, WithErrorWriter(os.Stderr), WithLevel(slog.LevelDebug)))

	log.Debug("debug")
	log.Info("info")
	log.Warn("warn")
	log.Error("error")
}

func TestRegressionReplaceAttrRedactsSecret(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(New(&out, WithReplaceAttr(func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == "password" {
			return slog.String("password", "[redacted]")
		}
		return a
	})))
	log.Info("login", "password", "secret")
	if bytes.Contains(out.Bytes(), []byte("secret")) {
		t.Fatalf("secret leaked: %s", out.String())
	}
}

func TestRegressionAllAttributesAndGroups(t *testing.T) {
	var out bytes.Buffer
	log := slog.New(New(&out)).WithGroup("request")
	log.Info("request", "method", "GET", "status", 200)
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	group, ok := got["request"].(map[string]any)
	if !ok || group["method"] != "GET" || group["status"] != float64(200) {
		t.Fatalf("grouped attributes missing: %s", out.String())
	}
}
