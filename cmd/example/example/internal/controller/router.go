package controller

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"time"

	"appserver/internal/config"

	"github.com/opentoys/pkg/injects"
)

type server struct {
	Mux    *http.ServeMux `inject:""`
	Config *config.App    `inject:""`
	http   *http.Server
}

var Server = &server{}

func init() {
	injects.Service.Register(Server, &injects.Config{Step: injects.AfterServer})
}

func (s *server) Register() error {
	listener, err := net.Listen("tcp", s.Config.Port)
	if err != nil {
		return err
	}
	s.http = &http.Server{Handler: s.Mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := s.http.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("HTTP server: %v", err)
		}
	}()
	log.Printf("listening on %s", listener.Addr())
	return nil
}

func (s *server) Shutdown(ctx context.Context) error {
	if s.http == nil {
		return nil
	}
	return s.http.Shutdown(ctx)
}

func RequestLog(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		defer func() { log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start)) }()
		next(w, r)
	}
}
