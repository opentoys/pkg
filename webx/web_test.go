package webx

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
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
