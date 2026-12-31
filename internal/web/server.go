package web

import (
	"context"
	"embed"
	"encoding/json"
	"forge-runner-autoscale/internal/driver"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"forge-runner-autoscale/internal/control"
)

//go:embed *.html *.css *.js favicon.svg OFL.txt
var assets embed.FS

type Server struct {
	mu            sync.Mutex
	engine        *control.Engine
	origin, login string
}

func New(e *control.Engine, origin, login string) *Server {
	return &Server{engine: e, origin: origin, login: login}
}
func (s *Server) Tick() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	return s.engine.Tick(ctx, time.Now())
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if s.engine.Mode != "demo" && (s.login == "" || r.Header.Get("Tailscale-User-Login") != s.login) {
		http.Error(w, "Accès refusé.", 403)
		return
	}
	if r.URL.Path != "/api" {
		http.FileServerFS(assets).ServeHTTP(w, r)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Method == "POST" {
		if r.Header.Get("Origin") != s.origin || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "Origine ou format invalide.", 403)
			return
		}
		var c control.Command
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if dec.Decode(&c) != nil || dec.Decode(&struct{}{}) != io.EOF {
			http.Error(w, "Commande invalide.", 400)
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if err := s.engine.Apply(ctx, time.Now(), c); err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
	} else if r.Method != "GET" {
		w.WriteHeader(405)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s.engine.View)
}

func (s *Server) PollActions(a *driver.Actions) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		activity, err := a.Snapshot(ctx)
		cancel()
		if err != nil {
			slog.Warn("actions statistics unavailable", "error", err)
			activity = driver.Activity{Failed: true}
		}
		s.mu.Lock()
		s.engine.Activity = &activity
		s.mu.Unlock()
		<-ticker.C
	}
}
