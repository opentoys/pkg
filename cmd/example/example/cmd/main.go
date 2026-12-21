package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "appserver/internal"
	"appserver/internal/config"
	"appserver/internal/controller"
	"appserver/internal/store"
	"github.com/opentoys/pkg/injects"
)

func init() {
	config.Load(".env", ".env."+os.Getenv("APP_ENV"))
	injects.Service.Register(&config.Config.App)
	injects.Service.Register(&config.Config.Store)
	injects.Service.Register(&config.Config.Login)
	injects.Service.Register(http.NewServeMux())
}
func main() {
	if err := injects.Service.Action(); err != nil {
		_ = store.Instance.Close()
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := controller.Server.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
	if err := store.Instance.Close(); err != nil {
		log.Printf("close store: %v", err)
	}
}
