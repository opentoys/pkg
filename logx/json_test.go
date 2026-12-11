package logx

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestMxx(t *testing.T) {
	var dout bytes.Buffer
	var err bytes.Buffer
	log := slog.New(New(&dout, WithLevelWriter(slog.LevelError, &err)))

	user := log.With("tag", "user")
	emp := log.With("tag", "employee")

	user.Debug("debug")
	user.Info("info")
	user.Warn("warn")
	user.Error("error")

	emp.Debug("debug")
	emp.Info("info")
	emp.Warn("warn")
	emp.Error("error")

	user.Info("hello", "data", map[string]any{"id": "xxxx"})

	fmt.Println(strings.Contains(err.String(), "ERROR"))
	fmt.Println("===================")
	fmt.Println(dout.String())
}

func TestXxx(t *testing.T) {
	log := slog.New(New(os.Stdout, WithLevelWriter(slog.LevelError, os.Stderr), WithLevel(slog.LevelDebug)))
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

func TestLevelWriters(t *testing.T) {
	var out, debug, info, warn, errorOut bytes.Buffer
	h := New(&out, WithLevelWriter(slog.LevelDebug, &debug), WithLevelWriter(slog.LevelInfo, &info), WithLevelWriter(slog.LevelWarn, &warn), WithLevelWriter(slog.LevelError, &errorOut))
	logger := slog.New(h).With("app", "test").WithGroup("request").With("id", 42)
	logger.Debug("debug")
	logger.Info("info")
	logger.Warn("warn")
	logger.Error("error")
	logger.Log(context.Background(), slog.Level(2), "custom")
	for _, tt := range []struct {
		name    string
		output  *bytes.Buffer
		message string
	}{{"debug", &debug, "debug"}, {"info", &info, "info"}, {"warn", &warn, "warn"}, {"error", &errorOut, "error"}, {"fallback", &out, "custom"}} {
		t.Run(tt.name, func(t *testing.T) {
			var got map[string]any
			if err := json.Unmarshal(tt.output.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			group, ok := got["request"].(map[string]any)
			if got["msg"] != tt.message || got["app"] != "test" || !ok || group["id"] != float64(42) {
				t.Fatalf("entry=%v", got)
			}
		})
	}
}

func TestLevelWriterFallbackAndFilter(t *testing.T) {
	var out, errorsOut, info bytes.Buffer
	logger := slog.New(New(&out, WithLevelWriter(slog.LevelError, &errorsOut), WithLevel(slog.LevelInfo), WithLevelWriter(slog.LevelInfo, &info), WithLevelWriter(slog.LevelWarn, nil)))
	logger.Debug("filtered")
	logger.Info("info")
	logger.Warn("discarded")
	logger.Error("error")
	logger.Log(context.Background(), slog.Level(12), "critical")
	if !strings.Contains(info.String(), `"msg":"info"`) || !strings.Contains(errorsOut.String(), `"msg":"error"`) || !strings.Contains(out.String(), `"msg":"critical"`) || strings.Contains(out.String(), "filtered") || strings.Contains(out.String(), "discarded") {
		t.Fatalf("out=%q info=%q errors=%q", out.String(), info.String(), errorsOut.String())
	}
}

func TestLevelWritersConcurrent(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(New(&out, WithLevelWriter(slog.LevelInfo, &out), WithLevelWriter(slog.LevelError, &out)))
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); logger.Info("info"); logger.Error("error") }()
	}
	wg.Wait()
	decoder := json.NewDecoder(&out)
	count := 0
	for {
		var entry map[string]any
		err := decoder.Decode(&entry)
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		count++
	}
	if count != 100 {
		t.Fatalf("got %d entries", count)
	}
}

func TestLevelWriterOptionOrder(t *testing.T) {
	var first, second bytes.Buffer
	logger := slog.New(New(io.Discard, WithLevelWriter(slog.LevelError, &first), WithLevelWriter(slog.LevelError, &second)))
	logger.Error("message")
	if first.Len() != 0 || !strings.Contains(second.String(), `"msg":"message"`) {
		t.Fatalf("first=%q second=%q", first.String(), second.String())
	}
}
