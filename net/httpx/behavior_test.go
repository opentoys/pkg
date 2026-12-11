package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestRequestBodies(t *testing.T) {
	type payload struct {
		Name string `json:"name" xml:"name"`
	}
	tests := []struct {
		name, contentType, want string
		configure               func(Request) Request
	}{
		{"string", "", "hello", func(r Request) Request { return r.SetBody("hello") }},
		{"bytes", "", "hello", func(r Request) Request { return r.SetBody([]byte("hello")) }},
		{"reader", "", "hello", func(r Request) Request { return r.SetBody(strings.NewReader("hello")) }},
		{"buffer", "", "hello", func(r Request) Request { return r.SetBody(bytes.NewBufferString("hello")) }},
		{"json", "application/json", `{"name":"alice"}`, func(r Request) Request { return r.SetJSON(payload{Name: "alice"}) }},
		{"xml", "text/xml", `<payload><name>alice</name></payload>`, func(r Request) Request { return r.SetXML(payload{Name: "alice"}) }},
		{"form", "application/x-www-form-urlencoded", "a=hello+world&b=2", func(r Request) Request { return r.SetFormData(map[string]string{"a": "hello world", "b": "2"}) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body, contentType string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				body = string(b)
				contentType = r.Header.Get("Content-Type")
			}))
			defer server.Close()
			_, err := tt.configure(New().R()).Post(context.Background(), server.URL)
			if err != nil || body != tt.want || contentType != tt.contentType {
				t.Fatalf("body=%q content-type=%q error=%v", body, contentType, err)
			}
		})
	}
}

func TestMultipartRequests(t *testing.T) {
	for _, tt := range []struct {
		name string
		data any
	}{{"strings", map[string]string{"name": "alice"}}, {"readers", map[string]io.Reader{"name": strings.NewReader("alice")}}} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseMultipartForm(1024); err != nil {
					t.Error(err)
					return
				}
				if got := r.FormValue("name"); got != "alice" {
					t.Errorf("name=%q", got)
				}
			}))
			defer server.Close()
			if _, err := New().SetMultipart(tt.data).Post(context.Background(), server.URL); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRequestCopiesConfiguration(t *testing.T) {
	c := New()
	c.SetHeaders(map[string]string{"X-Base": "original"}).SetQueryParams(map[string]string{"base": "one"})
	child := c.R().SetHeader("X-Child", "yes").SetQueryParam("child", "two")
	req, err := child.(*client).request(context.Background(), http.MethodGet, "http://example.test/path?existing=ok")
	if err != nil {
		t.Fatal(err)
	}
	if req.Header.Get("X-Base") != "original" || req.Header.Get("X-Child") != "yes" || !reflect.DeepEqual(req.URL.Query(), url.Values{"base": {"one"}, "child": {"two"}, "existing": {"ok"}}) {
		t.Fatalf("headers=%v query=%v", req.Header, req.URL.Query())
	}
	parent, err := c.request(context.Background(), http.MethodGet, "http://example.test")
	if err != nil {
		t.Fatal(err)
	}
	if parent.Header.Get("X-Child") != "" || parent.URL.Query().Get("child") != "" {
		t.Fatalf("child mutated parent: %v %v", parent.Header, parent.URL.Query())
	}
}

func TestResponseDecoding(t *testing.T) {
	for _, tt := range []struct {
		name, contentType, body string
		invalid                 bool
	}{{"json", "application/json", `{"name":"alice"}`, false}, {"xml", "application/xml", `<payload><name>alice</name></payload>`, false}, {"invalid json", "application/json", `{`, true}, {"invalid xml", "application/xml", `<`, true}} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", tt.contentType)
				_, _ = io.WriteString(w, tt.body)
			}))
			defer server.Close()
			var result struct {
				Name string `json:"name" xml:"name"`
			}
			body, err := New().SetResult(&result).Get(context.Background(), server.URL)
			if (err != nil) != tt.invalid || string(body) != tt.body || (!tt.invalid && result.Name != "alice") {
				t.Fatalf("body=%q result=%+v error=%v", body, result, err)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestRequestFailures(t *testing.T) {
	failure := errors.New("failure")
	t.Run("before callback", func(t *testing.T) {
		called := false
		c := New(WithClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { called = true; return nil, failure })}))
		c.BeforeRequest(func(*http.Request) error { return failure })
		_, err := c.Get(context.Background(), "http://example.test")
		if !errors.Is(err, failure) || called {
			t.Fatalf("error=%v transport called=%v", err, called)
		}
	})
	t.Run("invalid url", func(t *testing.T) {
		_, err := New().Get(context.Background(), "://bad")
		if err == nil {
			t.Fatal("expected URL error")
		}
	})
	t.Run("invalid json body", func(t *testing.T) {
		_, err := New().SetJSON(make(chan int)).Post(context.Background(), "http://example.test")
		var unsupported *json.UnsupportedTypeError
		if !errors.As(err, &unsupported) {
			t.Fatalf("error=%v", err)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		c := New(WithClient(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, context.DeadlineExceeded })}))
		_, err := c.Get(context.Background(), "http://example.test")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error=%v", err)
		}
	})
	t.Run("cancelled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		c := New(WithClient(&http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) { return nil, r.Context().Err() })}))
		_, err := c.Get(ctx, "http://example.test")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error=%v", err)
		}
	})
}
