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
	"net/url"
	"strings"
	"testing"
)

func TestSendList(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /abc", Chain(Recovery())(testabc))
	mux.HandleFunc("GET /panic", Chain(Recovery())(testabc))
	mux.HandleFunc("GET /error", Chain(Recovery())(testabc))

	api := Prefix(mux, "/api")
	order := Prefix(api, "/order/v1")
	recall := Prefix(order, "/recall")
	recall.HandleFunc("GET /list", Chain(Recovery())(testabc))

	api.HandleFunc("GET /user", Chain(Recovery())(testabc))

	api.HandleFunc("GET /user", Chain(Recovery(), encrypt())(Wrap(wrapper)))

	for _, v := range []string{
		"/abc", "/panic", "/error", "/404", "/api/order/v1/recall/list",
		"/api/user?hello=1",
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", v, nil)
		mux.ServeHTTP(w, r)
		fmt.Println(w.Body.String(), w.Body.Len())
	}
}

func testabc(w http.ResponseWriter, r *http.Request) {
	u, _ := url.ParseRequestURI(r.RequestURI)
	switch u.Path {
	case "/panic":
		panic(NewErrcode(-1, "hello panic"))
	case "/error":
		SendError(w, NewErrcode(100001, "asdhasdhd"))
	case "/api/user":
		panic(u.Path)
	case "/api/order/v1/recall/list":
		SendList(w, []string{""}, 10)
	default:
		Ok(w)
	}
}

func TestRegressionInternalErrorsAreNotExposed(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"panic": Recovery()(func(http.ResponseWriter, *http.Request) { panic("secret database password") }),
		"error": func(w http.ResponseWriter, _ *http.Request) {
			SendError(w, errors.New("secret database password"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler(w, httptest.NewRequest(http.MethodGet, "/", nil))
			if strings.Contains(w.Body.String(), "secret database password") {
				t.Fatalf("internal error exposed: %s", w.Body.String())
			}
		})
	}
}

func encrypt() Middleware {
	return func(hf http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var data struct {
				Data string `json:"data"`
				Iv   string `json:"iv"`
			}
			json.NewDecoder(r.Body).Decode(&data)
			r.Body = io.NopCloser(bytes.NewBufferString(data.Data))
		}
	}
}

func wrapper(ctx context.Context, in any) (out any, e error) {
	r := Request(ctx)
	r.Header.Get("")
	r.URL.Query().Get("")
	r.Cookie("")
	return
}
