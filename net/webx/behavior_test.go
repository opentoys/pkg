package webx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type standardResp struct {
	Code int32           `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

func TestMiddlewareChainAndPrefix(t *testing.T) {
	mux := http.NewServeMux()
	var trace []string

	mw := func(name string) Middleware {
		return func(next http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				trace = append(trace, name+":before")
				next(w, r)
				trace = append(trace, name+":after")
			}
		}
	}

	// 测试带前后斜杠的 Prefix 规范化以及洋葱模型执行顺序
	api := Prefix(mux, "/api/v1/", mw("m1"), mw("m2"))
	api.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) {
		trace = append(trace, "handler")
		// 验证 Context 中是否能取出原始 *http.Request
		Ok(w)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/ping", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}

	wantOrder := "m1:before,m2:before,handler,m2:after,m1:after"
	if got := strings.Join(trace, ","); got != wantOrder {
		t.Fatalf("middleware order mismatch:\ngot:  %s\nwant: %s", got, wantOrder)
	}
}

func TestRecoveryMiddleware(t *testing.T) {
	mux := http.NewServeMux()
	api := Prefix(mux, "/api", Recovery())

	api.HandleFunc("GET /panic-str", func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	})

	api.HandleFunc("GET /panic-errcode", func(w http.ResponseWriter, r *http.Request) {
		panic(NewErrcode(4003, "forbidden by panic"))
	})

	// 1. 普通 string panic -> 捕获并返回 500
	rec1 := httptest.NewRecorder()
	mux.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/api/panic-str", nil))
	if rec1.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on string panic, got %d", rec1.Code)
	}

	// 2. 业务 *Errcode panic -> 捕获并透传业务码 4003
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/panic-errcode", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 on Errcode panic, got %d", rec2.Code)
	}
	var resp standardResp
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp); err != nil || resp.Code != 4003 || resp.Msg != "forbidden by panic" {
		t.Fatalf("unexpected Errcode panic response: %+v, err=%v", resp, err)
	}
}

func TestWrapFullParamBinding(t *testing.T) {
	type NestedFilter struct {
		Keyword string `query:"kw"`
		Theme   string `cookie:"theme"`
	}

	type FullBindReq struct {
		// Go 1.22+ 路径参数
		UserID int64 `path:"id"`
		// URL Query 参数（标量、切片、Duration、指针）
		Page    int           `query:"page"`
		Tags    []string      `query:"tags"`
		Timeout time.Duration `query:"timeout"`
		OptFlag *bool         `query:"opt"`
		// Header 参数
		TraceID string `header:"X-Trace-Id"`
		// Cookie 参数
		SessionID string `cookie:"session_id"`
		RoleID    int    `cookie:"role_id"`
		// 嵌套结构体绑定
		Filter NestedFilter
		// JSON Body 参数
		Nickname string `json:"nickname"`
	}

	mux := http.NewServeMux()
	api := Prefix(mux, "/api/v1")

	api.HandleFunc("PUT /users/{id}", Wrap(func(ctx context.Context, in FullBindReq) (map[string]any, error) {
		if Request(ctx) == nil {
			t.Error("expected *http.Request in context")
		}
		return map[string]any{
			"user_id":    in.UserID,
			"page":       in.Page,
			"tags":       in.Tags,
			"timeout_ms": in.Timeout.Milliseconds(),
			"opt_flag":   in.OptFlag != nil && *in.OptFlag,
			"trace_id":   in.TraceID,
			"session_id": in.SessionID,
			"role_id":    in.RoleID,
			"keyword":    in.Filter.Keyword,
			"theme":      in.Filter.Theme,
			"nickname":   in.Nickname,
		}, nil
	}))

	body := `{"nickname":"gopher"}`
	target := "/api/v1/users/9527?page=3&tags=go,web&tags=cloud&timeout=2500ms&opt=true&kw=admin"
	req := httptest.NewRequest(http.MethodPut, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Trace-Id", "trace-abc-123")
	req.AddCookie(&http.Cookie{Name: "session_id", Value: "sess-xyz-999"})
	req.AddCookie(&http.Cookie{Name: "role_id", Value: "7"})
	req.AddCookie(&http.Cookie{Name: "theme", Value: "dark"})

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d, body: %s", rec.Code, rec.Body.String())
	}

	var resp standardResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response failed: %v", err)
	}

	var data map[string]any
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatalf("unmarshal data failed: %v", err)
	}

	checks := map[string]any{
		"user_id":    float64(9527),
		"page":       float64(3),
		"timeout_ms": float64(2500),
		"opt_flag":   true,
		"trace_id":   "trace-abc-123",
		"session_id": "sess-xyz-999",
		"role_id":    float64(7),
		"keyword":    "admin",
		"theme":      "dark",
		"nickname":   "gopher",
	}
	for k, want := range checks {
		if data[k] != want {
			t.Errorf("field %s = %v (%T), want %v (%T)", k, data[k], data[k], want, want)
		}
	}

	tags, ok := data["tags"].([]any)
	if !ok || len(tags) != 3 || tags[0] != "go" || tags[1] != "web" || tags[2] != "cloud" {
		t.Errorf("unexpected tags: %v", data["tags"])
	}
}

func TestWrapGetWithoutBodyAndErrorHandling(t *testing.T) {
	type GetReq struct {
		ID int `path:"id"`
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /items/{id}", Wrap(func(ctx context.Context, in GetReq) (string, error) {
		if in.ID == 404 {
			return "", fmt.Errorf("wrap err: %w", NewErrcode(1004, "item not found"))
		}
		if in.ID == 500 {
			return "", errors.New("database connection lost")
		}
		return fmt.Sprintf("item-%d", in.ID), nil
	}))

	// 1. 正常无 Body 的 GET 请求（验证不会报 invalid json）
	recOK := httptest.NewRecorder()
	mux.ServeHTTP(recOK, httptest.NewRequest(http.MethodGet, "/items/42", nil))
	if recOK.Code != http.StatusOK || recOK.Body.String() != "item-42" {
		t.Fatalf("GET without body failed: status=%d, body=%q", recOK.Code, recOK.Body.String())
	}

	// 2. 参数类型转换失败（id=abc 无法转为 int）-> 返回 400 业务码
	recBad := httptest.NewRecorder()
	mux.ServeHTTP(recBad, httptest.NewRequest(http.MethodGet, "/items/abc", nil))
	var badResp standardResp
	_ = json.Unmarshal(recBad.Body.Bytes(), &badResp)
	if badResp.Code != http.StatusBadRequest {
		t.Fatalf("expected bad request code 400, got %+v", badResp)
	}

	// 3. 包装后的 *Errcode -> HTTP 200 + 业务码 1004
	recBiz := httptest.NewRecorder()
	mux.ServeHTTP(recBiz, httptest.NewRequest(http.MethodGet, "/items/404", nil))
	var bizResp standardResp
	_ = json.Unmarshal(recBiz.Body.Bytes(), &bizResp)
	if recBiz.Code != http.StatusOK || bizResp.Code != 1004 || bizResp.Msg != "item not found" {
		t.Fatalf("expected wrapped Errcode 1004, got status=%d, resp=%+v", recBiz.Code, bizResp)
	}

	// 4. 普通内部错误 -> HTTP 500 + 不泄露敏感错误详情
	recSys := httptest.NewRecorder()
	mux.ServeHTTP(recSys, httptest.NewRequest(http.MethodGet, "/items/500", nil))
	var sysResp standardResp
	_ = json.Unmarshal(recSys.Body.Bytes(), &sysResp)
	if recSys.Code != http.StatusInternalServerError || sysResp.Code != -1 || strings.Contains(sysResp.Msg, "database") {
		t.Fatalf("expected masked 500 error, got status=%d, resp=%+v", recSys.Code, sysResp)
	}
}

func TestWrapResponseTypes(t *testing.T) {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /empty", Wrap(func(ctx context.Context, _ Empty) (Empty, error) {
		return Empty{}, nil
	}))

	mux.HandleFunc("GET /bytes", Wrap(func(ctx context.Context, _ Empty) ([]byte, error) {
		return []byte("raw-bytes"), nil
	}))

	mux.HandleFunc("GET /stream", Wrap(func(ctx context.Context, _ Empty) (io.Reader, error) {
		return bytes.NewBufferString("stream-content"), nil
	}))

	// 1. Empty 响应
	recEmpty := httptest.NewRecorder()
	mux.ServeHTTP(recEmpty, httptest.NewRequest(http.MethodPost, "/empty", nil))
	var emptyResp standardResp
	_ = json.Unmarshal(recEmpty.Body.Bytes(), &emptyResp)
	if recEmpty.Code != http.StatusOK || emptyResp.Msg != "ok" {
		t.Fatalf("unexpected Empty response: %+v", emptyResp)
	}

	// 2. []byte 响应
	recBytes := httptest.NewRecorder()
	mux.ServeHTTP(recBytes, httptest.NewRequest(http.MethodGet, "/bytes", nil))
	if recBytes.Body.String() != "raw-bytes" {
		t.Fatalf("unexpected []byte response: %q", recBytes.Body.String())
	}

	// 3. io.Reader 流响应
	recStream := httptest.NewRecorder()
	mux.ServeHTTP(recStream, httptest.NewRequest(http.MethodGet, "/stream", nil))
	if recStream.Body.String() != "stream-content" {
		t.Fatalf("unexpected io.Reader response: %q", recStream.Body.String())
	}
}
