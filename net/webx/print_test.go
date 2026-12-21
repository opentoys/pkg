package webx

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestPrintRoutes(t *testing.T) {
	mux := http.NewServeMux()
	handler := func(http.ResponseWriter, *http.Request) {}
	patterns := []string{"GET /users/{id}", "POST /users", "example.com/a", "/assets/{path...}", "/exact/{$}", "/plain"}
	for _, p := range patterns {
		mux.HandleFunc(p, handler)
	}
	for _, p := range []string{"/a1", "/a2", "/a3", "/a4", "/a5", "/a6", "/a7", "/a8", "/a9", "/a10"} {
		patterns = append(patterns, p)
		mux.HandleFunc(p, handler)
	}
	var out bytes.Buffer
	if err := PrintRoutes(&out, mux); err != nil {
		t.Fatal(err)
	}
	sort.Strings(patterns)
	got := strings.Split(strings.TrimSpace(out.String()), "\n")
	if !reflect.DeepEqual(got, patterns) {
		t.Fatalf("got %q want %q", got, patterns)
	}
}
func TestPrintRoutesNestedMux(t *testing.T) {
	mux := http.NewServeMux()
	middleware := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { w.Header().Set("X-Middleware", "ok"); next(w, r) }
	}
	sub := Prefix(mux, "/api", middleware)
	sub.HandleFunc("GET /users", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) })
	v1 := Prefix(sub, "/v1")
	v1.HandleFunc("POST /users/{id}", func(http.ResponseWriter, *http.Request) {})
	v1.HandleFunc("example.com/assets/{path...}", func(http.ResponseWriter, *http.Request) {})
	var parent, child bytes.Buffer
	if err := PrintRoutes(&parent, mux); err != nil {
		t.Fatal(err)
	}
	if err := PrintRoutes(&child, sub); err != nil {
		t.Fatal(err)
	}
	if parent.String() != "GET /api/users\nPOST /api/v1/users/{id}\nexample.com/api/v1/assets/{path...}\n" || child.String() != "GET /users\nPOST /v1/users/{id}\nexample.com/v1/assets/{path...}\n" {
		t.Fatalf("parent=%q child=%q", parent.String(), child.String())
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/users", nil))
	if w.Code != http.StatusOK || w.Body.String() != "ok" || w.Header().Get("X-Middleware") != "ok" {
		t.Fatalf("status=%d body=%q header=%v", w.Code, w.Body.String(), w.Header())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }
func TestPrintRoutesErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(http.ResponseWriter, *http.Request) {})
	if PrintRoutes(nil, mux) == nil || PrintRoutes(&bytes.Buffer{}, nil) == nil || PrintRoutes(failingWriter{}, mux) == nil {
		t.Fatal("expected error")
	}
}
