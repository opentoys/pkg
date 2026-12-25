package webx

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/opentoys/pkg/runtimex"
)

var b2s = runtimex.BytesToString
var s2b = runtimex.StringToBytes

type Empty struct{}

// 洋葱中间件组件
type Middleware func(http.HandlerFunc) http.HandlerFunc

// Chain 原生洋葱中间件模型
//
//	api := Prefix(mux, "/api/", Recovery())
//	api.HandleFunc("GET /user", Chain(Recovery())(testabc))
//	api.HandleFunc("GET /user", Chain(Recovery())(Wrap(wrapper)))
func Chain(mws ...Middleware) Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		for i := len(mws) - 1; i >= 0; i-- {
			next = mws[i](next)
		}
		return next
	}
}

type prefixHandler struct {
	prefix  string
	mux     *http.ServeMux
	handler http.Handler
}

func (h *prefixHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.handler.ServeHTTP(w, r) }

// Prefix
//
// api := Prefix(mux, "/api/", handler)
func Prefix(mux *http.ServeMux, prefix string, mws ...Middleware) (sub *http.ServeMux) {
	sub = http.NewServeMux()
	mux.Handle(prefix, &prefixHandler{prefix: prefix, mux: sub, handler: Chain(mws...)(http.StripPrefix(prefix, sub).ServeHTTP)})
	return
}

// 错误处理
type Errcode struct {
	Code int32  `json:"code"`
	Msg  string `json:"msg"`
}

func NewErrcode(code int32, msg string) *Errcode { return &Errcode{Code: code, Msg: msg} }

func (e *Errcode) Error() string { return e.Msg }

func (e *Errcode) Is(target error) bool {
	t, ok := target.(*Errcode)
	return ok && e.Code == t.Code
}

// http 方法
const jsontype = "application/json; charset=utf-8"

type response struct {
	Code int32  `json:"code"`
	Msg  string `json:"msg"`
	Data any    `json:"data,omitempty"`
}

func SendJson(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", jsontype)
	w.WriteHeader(http.StatusOK)
	Encode(w, &response{Msg: "ok", Data: data})
}

func SendList(w http.ResponseWriter, items any, total int64) {
	SendJson(w, map[string]any{"items": items, "total": total})
}

func SendError(w http.ResponseWriter, e error) {
	w.Header().Set("Content-Type", jsontype)
	switch v := e.(type) {
	case *Errcode:
		w.WriteHeader(http.StatusOK)
		Encode(w, v)
	default:
		w.WriteHeader(http.StatusInternalServerError)
		Encode(w, &response{Code: -1, Msg: http.StatusText(http.StatusInternalServerError)})
	}
}

func Ok(w http.ResponseWriter) {
	w.Header().Set("Content-Type", jsontype)
	w.WriteHeader(http.StatusOK)
	Encode(w, &response{Msg: "ok"})
}

var Encode = func(w http.ResponseWriter, v any) (e error) {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

var Decode = func(buf []byte, v any) (e error) { return json.Unmarshal(buf, v) }

// 自动解析 path/header/query/cookie
//
// SetBuildParams(false) 关闭解析
// SetMaxBody(1<<20) 调整最大 body 解析
func Wrap[I any, O any](fn func(context.Context, I) (O, error)) http.HandlerFunc {
	return Wrapper[I, O](fn).ServeHTTP
}

type request struct{}

func Request(ctx context.Context) *http.Request {
	r := ctx.Value(request{})
	if r == nil {
		return &http.Request{}
	}
	return r.(*http.Request)
}

var BuildRequestParams = true // Wrappeer 否自动解析 path/header/query/cookie

type Wrapper[I any, O any] func(ctx context.Context, in I) (out O, e error)

func (f Wrapper[I, O]) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in I
	if r.Body != nil && r.Body != http.NoBody {
		buf, err := io.ReadAll(r.Body)
		if err != nil {
			SendError(w, NewErrcode(-1, "invalid request body"))
			return
		}
		if len(buf) > 0 {
			switch p := any(&in).(type) {
			case *string:
				*p = b2s(buf)
			case *[]byte:
				*p = buf
			case *Empty:
			default:
				if err := Decode(buf, &in); err != nil {
					SendError(w, NewErrcode(-1, "invalid json: "+err.Error()))
					return
				}
			}
		}
	}

	if BuildRequestParams { // 2. 自动绑定 path / query / header 参数
		if err := ParseRequestParams(r, &in); err != nil {
			SendError(w, NewErrcode(-1, err.Error()))
			return
		}
	}

	// 执行业务逻辑
	resp, err := f(r.Context(), in)
	if err != nil {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusInternalServerError)
		SendError(w, NewErrcode(-1, err.Error()))
		return
	}
	// 输出响应
	switch v := any(resp).(type) {
	case Empty, *Empty:
		Ok(w)
	case string:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, v)
	case []byte:
		w.Header().Set("Content-Type", http.DetectContentType(v))
		_, _ = w.Write(v)
	case io.Reader:
		w.Header().Set("Content-Type", "application/octet-stream")
		io.Copy(w, v)
	default:
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = Encode(w, v)
	}
}

func Shutdown(srv *http.Server, timeout time.Duration) {
	// 监听到终止信号
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(ch)
	<-ch

	// 执行终止，设置终止超时
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	log.Println("shutting down http server...")
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("http shutdown error: %v", err)
		_ = srv.Close()
	}
	log.Println("http server stopped")
}
