package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"appserver/internal/config"
	"appserver/internal/service"
	"appserver/internal/store"
	"github.com/opentoys/pkg/injects"
)

func TestInjectedUserRoutes(t *testing.T) {
	registry := injects.NewInjects()
	mux := http.NewServeMux()
	db := &store.Store{}
	users := &service.Users{}
	route := &user{}
	registry.Register(route, &injects.Config{Step: injects.AfterStore + 1})
	registry.Register(users, &injects.Config{Step: injects.AfterStore})
	registry.Register(db, &injects.Config{Step: injects.AfterConfig})
	registry.Register(&config.Store{Path: filepath.Join(t.TempDir(), "data.db")})
	registry.Register(mux)
	if err := registry.Action(); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	request := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	created := request("POST", "/user/", `{"name":" Alice "}`)
	var result struct {
		Code int          `json:"code"`
		Data service.User `json:"data"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil || created.Code != 200 || result.Data.ID == "" || result.Data.Name != "Alice" {
		t.Fatalf("create: %d %s err=%v", created.Code, created.Body, err)
	}
	found := request("GET", "/user/"+result.Data.ID, "")
	if !strings.Contains(found.Body.String(), `"name":"Alice"`) {
		t.Fatalf("find: %s", found.Body)
	}
	list := request("GET", "/user/", "")
	if !strings.Contains(list.Body.String(), `"total":1`) {
		t.Fatalf("list: %s", list.Body)
	}
	if got := request("POST", "/user/", `{`); got.Code != http.StatusBadRequest {
		t.Fatalf("invalid json: %d", got.Code)
	}
	if got := request("POST", "/user/", `{"name":" "}`); !strings.Contains(got.Body.String(), `"code":10002`) {
		t.Fatalf("empty name: %s", got.Body)
	}
	if got := request("GET", "/user/missing", ""); !strings.Contains(got.Body.String(), `"code":10001`) {
		t.Fatalf("missing user: %s", got.Body)
	}
}
