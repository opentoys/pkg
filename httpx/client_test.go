package httpx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type regressionLogger struct{ output bytes.Buffer }

func (l *regressionLogger) Infof(_ context.Context, format string, args ...any) {
	fmt.Fprintf(&l.output, format, args...)
}

func TestRegressionDefaultClientDoesNotPanic(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer server.Close()
	defer func() {
		if v := recover(); v != nil {
			t.Errorf("panicked: %v", v)
		}
	}()
	if _, err := New().R().Get(context.Background(), server.URL); err != nil {
		t.Fatal(err)
	}
}

func TestRegressionRequestSettingsAndCallbacks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" || r.URL.Query().Get("filter") != "active" {
			t.Errorf("request settings missing: header=%v query=%v", r.Header, r.URL.Query())
		}
		_, _ = io.WriteString(w, `{"value":"ok"}`)
	}))
	defer server.Close()
	log := &regressionLogger{}
	client := New(WithLogger(log))
	before, after := false, false
	client.BeforeRequest(func(*http.Request) error { before = true; return nil })
	client.AfterResponse(func(*http.Response) error { after = true; return nil })
	var result struct {
		Value string `json:"value"`
	}
	_, err := client.R().SetHeader("Authorization", "Bearer token").SetQueryParam("filter", "active").SetResult(&result).Get(context.Background(), server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if !before || !after || result.Value != "ok" {
		t.Errorf("before=%v after=%v result=%+v", before, after, result)
	}
}

type regressionBody struct{ closed bool }

func (*regressionBody) Read([]byte) (int, error) { return 0, io.EOF }
func (b *regressionBody) Close() error           { b.closed = true; return nil }

type regressionTransport struct{ body *regressionBody }

func (t regressionTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: t.body}, nil
}

func TestRegressionDoClosesResponseBody(t *testing.T) {
	body := &regressionBody{}
	c := New(WithLogger(&regressionLogger{}), WithClient(&http.Client{Transport: regressionTransport{body}}))
	if _, err := c.R().Get(context.Background(), "http://example.test"); err != nil {
		t.Fatal(err)
	}
	if !body.closed {
		t.Error("response body was not closed")
	}
}

func TestResponseClosesBodyWhenCallbackFails(t *testing.T) {
	body := &regressionBody{}
	c := New(WithClient(&http.Client{Transport: regressionTransport{body}}))
	c.AfterResponse(func(*http.Response) error { return errors.New("callback failed") })
	if _, err := c.Response(context.Background(), http.MethodGet, "http://example.test"); err == nil || !body.closed {
		t.Fatalf("callback error = %v, body closed = %v", err, body.closed)
	}
}

func TestDirectFormRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil || r.Form.Get("key") != "value" {
			t.Errorf("form = %v, error = %v", r.Form, err)
		}
	}))
	defer server.Close()
	if _, err := New().SetFormData(map[string]string{"key": "value"}).Post(context.Background(), server.URL); err != nil {
		t.Fatal(err)
	}
}

func TestRegressionLoggerDoesNotExposeSecrets(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Set-Cookie", "session=secret-cookie")
		_, _ = io.WriteString(w, "secret-response")
	}))
	defer server.Close()
	log := &regressionLogger{}
	_, err := New(WithLogger(log)).R().Get(context.Background(), server.URL+"?token=secret-token")
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"secret-cookie", "secret-response", "secret-token"} {
		if strings.Contains(log.output.String(), secret) {
			t.Errorf("log exposes %q", secret)
		}
	}
}
