package webx

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// 洋葱中间件组件
type Middleware func(http.HandlerFunc) http.HandlerFunc

func Chain(mws ...Middleware) Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		for i := len(mws) - 1; i >= 0; i-- {
			next = mws[i](next)
		}
		return next
	}
}

func Prefix(mux *http.ServeMux, prefix string) (sub *http.ServeMux) {
	sub = http.NewServeMux()
	mux.Handle(prefix+"/", http.StripPrefix(prefix, sub))
	return
}

// 默认中间件
func Recovery() Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if i := recover(); i != nil {
					err, ok := i.(error)
					if !ok {
						SendError(w, fmt.Errorf("webx recovery any: %v", i))
						return
					}
					SendError(w, fmt.Errorf("webx recovery error: %w", err))
				}
			}()
			next(w, r)
		}
	}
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

func ParseJsonBody(r *http.Request, v any) (e error) {
	defer r.Body.Close()
	return json.NewDecoder(r.Body).Decode(v)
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
	return json.NewEncoder(w).Encode(v)
}
