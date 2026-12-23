package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testPayload struct {
	XMLName xml.Name `json:"-" xml:"payload"`
	ID      int      `json:"id" xml:"id"`
	Name    string   `json:"name" xml:"name"`
}

type mockLogger struct {
	count atomic.Int32
}

func (l *mockLogger) Infof(ctx context.Context, msg string, keyvals ...any) {
	l.count.Add(1)
}

func TestBaseURLHeadersAndQuery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/users/profile" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("page"); got != "2" {
			t.Errorf("expected query page=2, got %q", got)
		}
		if got := r.URL.Query().Get("tag"); got != "go" {
			t.Errorf("expected query tag=go, got %q", got)
		}
		// 验证单次 SetHeader 覆盖了 DefaultHeader，而不是重复追加
		authHeaders := r.Header.Values("Authorization")
		if len(authHeaders) != 1 || authHeaders[0] != "Bearer override-token" {
			t.Errorf("expected single overridden Authorization header, got %v", authHeaders)
		}
		// 验证 AddHeader 保留了多个值
		xCustom := r.Header.Values("X-Custom")
		if len(xCustom) != 2 || xCustom[0] != "v1" || xCustom[1] != "v2" {
			t.Errorf("expected X-Custom [v1 v2], got %v", xCustom)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	logger := &mockLogger{}
	cli := New(
		WithBaseURL(srv.URL+"/api/v1/"),
		WithDefaultHeader("Authorization", "Bearer default-token"),
		WithDefaultHeaders(map[string]string{"X-Custom": "v1"}),
		WithLogger(logger),
	)

	body, err := cli.R().
		SetHeader("Authorization", "Bearer override-token").
		AddHeader("X-Custom", "v2").
		SetQueryParam("page", "2").
		SetQueryParams(map[string]string{"tag": "go"}).
		Get(context.Background(), "/users/profile")

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(body) != "ok" {
		t.Fatalf("expected body 'ok', got %q", string(body))
	}
	if logger.count.Load() != 1 {
		t.Fatalf("expected logger called once, got %d", logger.count.Load())
	}

	// 验证全局 Client 的默认 Header 未被单次请求污染
	if got := cli.header.Get("Authorization"); got != "Bearer default-token" {
		t.Fatalf("global client header polluted: %q", got)
	}
}

func TestJSONXMLAndFormData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json":
			if !strings.Contains(r.Header.Get("Content-Type"), "application/json") {
				t.Errorf("expected json content-type, got %q", r.Header.Get("Content-Type"))
			}
			var in testPayload
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Errorf("decode json body: %v", err)
			}
			in.ID += 100
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(in)

		case "/xml":
			if !strings.Contains(r.Header.Get("Content-Type"), "text/xml") {
				t.Errorf("expected xml content-type, got %q", r.Header.Get("Content-Type"))
			}
			var in testPayload
			if err := xml.NewDecoder(r.Body).Decode(&in); err != nil {
				t.Errorf("decode xml body: %v", err)
			}
			in.Name = "xml-" + in.Name
			w.Header().Set("Content-Type", "application/xml")
			_ = xml.NewEncoder(w).Encode(in)

		case "/form":
			if !strings.Contains(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
				t.Errorf("expected form content-type, got %q", r.Header.Get("Content-Type"))
			}
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse form: %v", err)
			}
			_, _ = fmt.Fprintf(w, "%s:%s", r.FormValue("user"), r.FormValue("role"))
		}
	}))
	defer srv.Close()

	cli := New(WithBaseURL(srv.URL))
	ctx := context.Background()

	// 1. JSON 请求与自动反序列化
	var jsonOut testPayload
	_, err := cli.R().
		SetJSON(testPayload{ID: 1, Name: "alice"}).
		SetResult(&jsonOut).
		Post(ctx, "/json")
	if err != nil || jsonOut.ID != 101 || jsonOut.Name != "alice" {
		t.Fatalf("JSON test failed: out=%+v, err=%v", jsonOut, err)
	}

	// 2. XML 请求与自动反序列化
	var xmlOut testPayload
	_, err = cli.R().
		SetXML(testPayload{ID: 2, Name: "bob"}).
		SetResult(&xmlOut).
		Do(ctx, http.MethodPut, "/xml")
	if err != nil || xmlOut.ID != 2 || xmlOut.Name != "xml-bob" {
		t.Fatalf("XML test failed: out=%+v, err=%v", xmlOut, err)
	}

	// 3. FormData 表单请求
	formResp, err := cli.R().
		SetFormData(map[string]string{"user": "tom", "role": "admin"}).
		Post(ctx, "/form")
	if err != nil || string(formResp) != "tom:admin" {
		t.Fatalf("Form test failed: resp=%q, err=%v", string(formResp), err)
	}
}

func TestMultipartUpload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			t.Fatalf("ParseMultipartForm failed: %v", err)
		}

		// 检查字段表单
		if got := r.FormValue("desc"); got != "avatar-upload" {
			t.Errorf("expected form field desc='avatar-upload', got %q", got)
		}

		// 检查 File 结构体上传
		f1, h1, err := r.FormFile("avatar")
		if err != nil {
			t.Fatalf("FormFile avatar failed: %v", err)
		}
		defer f1.Close()
		b1, _ := io.ReadAll(f1)
		if h1.Filename != "me.png" || string(b1) != "PNG_BINARY_DATA" {
			t.Errorf("unexpected avatar file: name=%q, data=%q", h1.Filename, string(b1))
		}

		// 检查 Reader 文件上传
		f2, h2, err := r.FormFile("doc")
		if err != nil {
			t.Fatalf("FormFile doc failed: %v", err)
		}
		defer f2.Close()
		b2, _ := io.ReadAll(f2)
		if h2.Filename != "readme.txt" || string(b2) != "HELLO_DOC" {
			t.Errorf("unexpected doc file: name=%q, data=%q", h2.Filename, string(b2))
		}

		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	cli := New(WithBaseURL(srv.URL))
	ctx := context.Background()

	// 测试 []File 多文件上传（混合 Content 与 Reader）
	_, err := cli.R().
		SetMultipart([]File{
			{FieldName: "avatar", FileName: "me.png", Content: []byte("PNG_BINARY_DATA")},
			{FieldName: "doc", FileName: "readme.txt", Reader: strings.NewReader("HELLO_DOC")},
		}).
		Post(ctx, "/upload")
	if err != nil {
		t.Fatalf("Multipart []File upload failed: %v", err)
	}

	// 测试 map[string]string 表单上传
	_, err = cli.R().
		SetMultipart(map[string]string{"desc": "avatar-upload"}).
		Post(ctx, "/upload-fields")
	if err != nil {
		t.Fatalf("Multipart map[string]string failed: %v", err)
	}

	// 测试不支持的 Multipart 类型报错
	_, err = cli.R().
		SetMultipart(12345).
		Post(ctx, "/upload")
	if err == nil {
		t.Fatal("expected error for unsupported multipart type")
	}
}

func TestHTTPErrorAndHooksAndTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/error-500":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"code":500,"msg":"internal error"}`))
		case "/slow":
			time.Sleep(120 * time.Millisecond)
			w.WriteHeader(http.StatusOK)
		case "/hooks":
			if r.Header.Get("X-Before") != "injected" {
				t.Errorf("BeforeRequest hook did not run")
			}
			w.Header().Set("X-Server", "ok")
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	cli := New(WithBaseURL(srv.URL))
	ctx := context.Background()

	// 1. 默认非 2xx 状态码返回 *HTTPError，且不触发 JSON 解析失败
	var res map[string]any
	rawBody, err := cli.R().SetResult(&res).Get(ctx, "/error-500")
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("expected *HTTPError, got %T: %v", err, err)
	}
	if httpErr.StatusCode != http.StatusInternalServerError {
		t.Errorf("expected status 500, got %d", httpErr.StatusCode)
	}
	if string(rawBody) != `{"code":500,"msg":"internal error"}` {
		t.Errorf("expected raw body returned even on error, got %q", string(rawBody))
	}

	// 2. IgnoreStatusError 忽略状态码错误并正常解析结果
	var errRes map[string]any
	_, err = cli.R().
		IgnoreStatusError().
		SetResult(&errRes).
		Get(ctx, "/error-500")
	if err != nil || errRes["msg"] != "internal error" {
		t.Fatalf("IgnoreStatusError failed: res=%+v, err=%v", errRes, err)
	}

	// 3. BeforeRequest / AfterResponse 钩子验证
	afterCalled := false
	_, err = cli.R().
		BeforeRequest(func(req *http.Request) error {
			req.Header.Set("X-Before", "injected")
			return nil
		}).
		AfterResponse(func(resp *http.Response) error {
			afterCalled = resp.Header.Get("X-Server") == "ok"
			return nil
		}).
		Get(ctx, "/hooks")
	if err != nil || !afterCalled {
		t.Fatalf("hooks test failed: afterCalled=%v, err=%v", afterCalled, err)
	}

	// 4. 请求超时控制
	timeoutCli := New(WithBaseURL(srv.URL), WithTimeout(30*time.Millisecond))
	_, err = timeoutCli.Get(ctx, "/slow")
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded error, got %v", err)
	}
}

func TestConcurrencySafety(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Worker-ID")
		q := r.URL.Query().Get("worker")
		if id != q {
			t.Errorf("header/query mismatch across goroutines: header=%s, query=%s", id, q)
		}
		_, _ = bytes.NewBufferString(id).WriteTo(w)
	}))
	defer srv.Close()

	// 全局单例 Client 在 50 个并发协程中高频派生 R()
	cli := New(
		WithBaseURL(srv.URL),
		WithDefaultHeader("X-App", "shared"),
	)

	const workers = 50
	var wg sync.WaitGroup
	wg.Add(workers)

	for i := 0; i < workers; i++ {
		go func(id int) {
			defer wg.Done()
			idStr := fmt.Sprintf("%d", id)
			body, err := cli.R().
				SetHeader("X-Worker-ID", idStr).
				SetQueryParam("worker", idStr).
				Get(context.Background(), "/echo")
			if err != nil {
				t.Errorf("worker %d failed: %v", id, err)
				return
			}
			if string(body) != idStr {
				t.Errorf("worker %d got %q, want %q", id, string(body), idStr)
			}
		}(i)
	}
	wg.Wait()
}
