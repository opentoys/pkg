package webx

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"

	"github.com/opentoys/pkg/crypto/aes"
	"github.com/opentoys/pkg/mathx"
	"github.com/opentoys/pkg/runtimex/validate"
)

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
			next(w, r.WithContext(WithStore(r.Context())))
		}
	}
}

// 限制请求 body 最大值
func MaxBodyLimit(n int64) Middleware {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil && r.Body != http.NoBody {
				r.Body = http.MaxBytesReader(w, r.Body, n)
			}
			next(w, r)
		}
	}
}

// 解析 body
//
// 解析请求头参数, 受 BuildRequestParams 参数控制
//
// 解析 json body
//
// 参数校验
func ParseJsonBody(r *http.Request, v any) (e error) {
	defer r.Body.Close()
	if BuildRequestParams {
		if e = ParseRequestParams(r, v); e != nil {
			return
		}
	}
	buf, e := io.ReadAll(r.Body)
	if e != nil {
		return
	}
	if e = Decode(buf, v); e != nil {
		return
	}
	return validate.Validate(v)
}

// AesEncrypt 加密中间件
//
// 内置了自定义 writer, 支持请求解密，响应前加密
func AesEncrypt(m aes.Mode, pad aes.Padding, key string) Middleware {
	c := aes.New(m, pad)
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			buf, e := io.ReadAll(r.Body)
			if e != nil {
				SendError(w, NewErrcode(-1, "invalid request body"))
				return
			}
			r.Body.Close()
			var data struct {
				Data string `json:"data"`
				Iv   string `json:"iv"`
			}
			if e := Decode(buf, &data); e != nil {
				SendError(w, NewErrcode(-1, "invalid json body"))
				return
			}
			if buf, e = base64.RawStdEncoding.DecodeString(data.Data); e != nil {
				SendError(w, NewErrcode(-1, "invalid base64 body"))
				return
			}
			if buf, e = c.Decrypt(s2b(key), s2b(data.Iv), buf); e != nil {
				SendError(w, NewErrcode(-1, "invalid aes body"))
				return
			}
			r.Body = io.NopCloser(bytes.NewBuffer(buf))
			rw := NewResponseWriter(w, true)
			next(rw, r)
			iv := mathx.Random(key, 16)
			if buf, e = c.Encrypt(s2b(key), s2b(iv), rw.Body()); e != nil {
				SendError(w, NewErrcode(-1, "invalid send aes body"))
				return
			}
			SendJson(w, map[string]any{"data": base64.RawStdEncoding.EncodeToString(buf), "iv": iv})
		}
	}
}
