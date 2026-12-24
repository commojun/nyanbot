package handler

import (
	"context"
	"log"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/commojun/nyanbot/internal/config"
)

type Server struct {
	APIs []API
	// Routes: API 型に収まらないハンドラー (パス → ハンドラー)
	Routes map[string]http.Handler
	Port   int
}

func NewServer(cfg config.Config, version string) (*Server, error) {
	apis, err := newAPIs(cfg)
	if err != nil {
		return nil, err
	}
	routes, err := newMCPRoutes(cfg, version)
	if err != nil {
		return nil, err
	}
	return &Server{
		APIs:   apis,
		Routes: routes,
		Port:   cfg.ServerPort,
	}, nil
}

func (server *Server) Start(ctx context.Context) error {
	mux := http.NewServeMux()
	for _, api := range server.APIs {
		newApi := api
		mux.HandleFunc(newApi.MakeHundleFunc())
		log.Printf("Registered API: %s", api.Name)
	}
	for path, h := range server.Routes {
		mux.Handle(path, h)
		log.Printf("Registered route: %s", path)
	}

	port := strconv.Itoa(server.Port)
	httpSrv := &http.Server{
		Addr:    ":" + port,
		Handler: mux,
		BaseContext: func(_ net.Listener) context.Context {
			return ctx
		},
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("Start server port:%s", port)
		errCh <- httpSrv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		log.Println("shutdown signal received, shutting down HTTP server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			return err
		}
		return nil
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			return err
		}
		return nil
	}
}
