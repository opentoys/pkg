package webx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestChainOrder(t *testing.T) {
	var order []string
	middleware := func(name string) Middleware {
		return func(next http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				order = append(order, name+" before")
				next(w, r)
				order = append(order, name+" after")
			}
		}
	}
	handler := Chain(middleware("one"), middleware("two"))(func(http.ResponseWriter, *http.Request) { order = append(order, "handler") })
	handler(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	if want := []string{"one before", "two before", "handler", "two after", "one after"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("order=%v", order)
	}
	called := false
	Chain()(func(http.ResponseWriter, *http.Request) { called = true })(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	if !called {
		t.Fatal("empty chain did not call handler")
	}
}

func TestPrefixRouting(t *testing.T) {
	mux := http.NewServeMux()
	sub := Prefix(mux, "/api")
	sub.HandleFunc("/items", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, r.URL.Path) })
	for _, tt := range []struct {
		path   string
		status int
		body   string
	}{{"/api/items", 200, "/items"}, {"/items", 404, ""}, {"/api/missing", 404, ""}} {
		t.Run(tt.path, func(t *testing.T) {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tt.path, nil))
			if w.Code != tt.status || (tt.body != "" && w.Body.String() != tt.body) {
				t.Fatalf("status=%d body=%q", w.Code, w.Body.String())
			}
		})
	}
}

func TestJSONResponses(t *testing.T) {
	tests := []struct {
		name   string
		send   func(http.ResponseWriter)
		status int
		want   map[string]any
	}{
		{"json", func(w http.ResponseWriter) { SendJson(w, map[string]any{"name": "alice"}) }, 200, map[string]any{"code": float64(0), "msg": "ok", "data": map[string]any{"name": "alice"}}},
		{"list", func(w http.ResponseWriter) { SendList(w, []string{"a", "b"}, 2) }, 200, map[string]any{"code": float64(0), "msg": "ok", "data": map[string]any{"items": []any{"a", "b"}, "total": float64(2)}}},
		{"ok", Ok, 200, map[string]any{"code": float64(0), "msg": "ok"}},
		{"errcode", func(w http.ResponseWriter) { SendError(w, NewErrcode(42, "invalid")) }, 200, map[string]any{"code": float64(42), "msg": "invalid"}},
		{"internal", func(w http.ResponseWriter) { SendError(w, errors.New("secret")) }, 500, map[string]any{"code": float64(-1), "msg": "Internal Server Error"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			tt.send(w)
			var got map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if w.Code != tt.status || w.Header().Get("Content-Type") != jsontype || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("status=%d headers=%v body=%v", w.Code, w.Header(), got)
			}
		})
	}
}

type trackedBody struct {
	io.Reader
	closed bool
}

func (b *trackedBody) Close() error { b.closed = true; return nil }
func TestParseJsonBody(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		want       int
		invalid    bool
	}{{"valid", `{"value":42}`, 42, false}, {"invalid", `{`, 0, true}, {"empty", "", 0, true}} {
		t.Run(tt.name, func(t *testing.T) {
			body := &trackedBody{Reader: strings.NewReader(tt.body)}
			r := httptest.NewRequest(http.MethodPost, "/", nil)
			r.Body = body
			var result struct {
				Value int `json:"value"`
			}
			err := ParseJsonBody(r, &result)
			if (err != nil) != tt.invalid || result.Value != tt.want || !body.closed {
				t.Fatalf("result=%+v error=%v closed=%v", result, err, body.closed)
			}
		})
	}
}

func TestRecoveryAndErrcode(t *testing.T) {
	for _, value := range []any{"secret", errors.New("secret"), NewErrcode(7, "secret")} {
		t.Run(fmt.Sprintf("%T", value), func(t *testing.T) {
			w := httptest.NewRecorder()
			Recovery()(func(http.ResponseWriter, *http.Request) { panic(value) })(w, httptest.NewRequest(http.MethodGet, "/", nil))
			if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "secret") {
				t.Fatalf("status=%d body=%q", w.Code, w.Body.String())
			}
		})
	}
	err := NewErrcode(7, "one")
	if err.Error() != "one" || !errors.Is(err, NewErrcode(7, "other")) || errors.Is(err, NewErrcode(8, "one")) || errors.Is(err, errors.New("one")) {
		t.Fatal("unexpected error matching")
	}
}
