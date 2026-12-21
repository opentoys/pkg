package controller

import (
	"errors"
	"net/http"
	"strings"

	"appserver/internal/service"

	"github.com/opentoys/pkg/encoding/docdb"
	"github.com/opentoys/pkg/injects"
	"github.com/opentoys/pkg/net/webx"
)

type user struct {
	Mux   *http.ServeMux `inject:""`
	Users *service.Users `inject:""`
}

func init() { injects.Service.Register(&user{}, &injects.Config{Step: injects.AfterStore + 1}) }
func (s *user) Register() error {
	routes := webx.Prefix(s.Mux, "/user", webx.Recovery(), RequestLog)
	routes.HandleFunc("GET /", s.list)
	routes.HandleFunc("GET /{id}", s.get)
	routes.HandleFunc("POST /", s.create)
	routes.HandleFunc("POST /info", s.info)
	routes.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "login not implemented", http.StatusNotImplemented)
	})
	return nil
}
func (s *user) list(w http.ResponseWriter, r *http.Request) {
	users, err := s.Users.List(r.Context())
	if err != nil {
		webx.SendError(w, err)
		return
	}
	webx.SendList(w, users, int64(len(users)))
}
func (s *user) get(w http.ResponseWriter, r *http.Request) { s.respondUser(w, r, r.PathValue("id")) }
func (s *user) info(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := webx.ParseJsonBody(r, &in); err != nil || strings.TrimSpace(in.ID) == "" {
		http.Error(w, "invalid user ID", http.StatusBadRequest)
		return
	}
	s.respondUser(w, r, in.ID)
}
func (s *user) respondUser(w http.ResponseWriter, r *http.Request, id string) {
	u, err := s.Users.Find(r.Context(), id)
	if errors.Is(err, docdb.ErrNotFound) {
		webx.SendError(w, webx.NewErrcode(10001, "用户不存在"))
		return
	}
	if err != nil {
		webx.SendError(w, err)
		return
	}
	webx.SendJson(w, u)
}
func (s *user) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := webx.ParseJsonBody(r, &in); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	u, err := s.Users.Create(r.Context(), in.Name)
	if errors.Is(err, service.ErrEmptyName) {
		webx.SendError(w, webx.NewErrcode(10002, "姓名不能为空"))
		return
	}
	if err != nil {
		webx.SendError(w, err)
		return
	}
	webx.SendJson(w, u)
}
