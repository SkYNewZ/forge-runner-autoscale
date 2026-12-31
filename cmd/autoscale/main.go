package main

import (
	"errors"
	"forge-runner-autoscale/internal/control"
	"forge-runner-autoscale/internal/driver"
	"forge-runner-autoscale/internal/web"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"time"
)

func main() {
	if err := run(); err != nil {
		slog.Error("autoscale", "error", err)
		os.Exit(1)
	}
}
func run() error {
	mode, origin, login := os.Getenv("RUN_MODE"), os.Getenv("PUBLIC_URL"), os.Getenv("ADMIN_LOGIN")
	var e *control.Engine
	interval := time.Minute
	if mode == "demo" {
		origin = "http://127.0.0.1:8080"
		e = control.Example(time.Now())
		interval = 2 * time.Second
	} else {
		if mode != "observe" && mode != "live" {
			return errors.New("set RUN_MODE to observe, live or demo")
		}
		u, err := url.Parse(origin)
		if err != nil || u.Hostname() == "" || origin != "https://"+u.Host || login == "" {
			return errors.New("set PUBLIC_URL to an HTTPS origin and ADMIN_LOGIN to the Tailscale login")
		}
		dir := os.Getenv("DATA_DIR")
		if dir == "" {
			return errors.New("set DATA_DIR")
		}
		if err = os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		providers := map[string]struct {
			token string
			open  func() (driver.Cloud, error)
		}{"hetzner": {"HCLOUD_TOKEN", driver.NewHetzner}, "upcloud": {"UPCLOUD_TOKEN", driver.NewUpCloud}}
		provider := os.Getenv("PROVIDER")
		if provider == "" {
			provider = "hetzner"
		}
		if _, ok := providers[provider]; !ok {
			return errors.New("PROVIDER must be hetzner or upcloud")
		}
		clouds := map[string]driver.Cloud{}
		for name, p := range providers {
			if name != provider && os.Getenv(p.token) == "" {
				continue
			}
			if clouds[name], err = p.open(); err != nil {
				return err
			}
		}
		forge, err := driver.NewForge()
		if err != nil {
			return err
		}
		var notify func(string)
		token, user := os.Getenv("PUSHOVER_TOKEN"), os.Getenv("PUSHOVER_USER")
		if token != "" || user != "" {
			if token == "" || user == "" {
				return errors.New("set both PUSHOVER_TOKEN and PUSHOVER_USER")
			}
			notify = func(msg string) {
				go func() {
					if err := driver.Push("https://api.pushover.net/1/messages.json", token, user, origin, msg); err != nil {
						slog.Warn("notification", "error", err)
					}
				}()
			}
		}
		e, err = control.New(mode, dir, provider, clouds, forge, notify)
		if err != nil {
			return err
		}
	}
	s := web.New(e, origin, login)
	if err := s.Tick(); err != nil {
		return err
	}
	go func() {
		for range time.NewTicker(interval).C {
			if err := s.Tick(); err != nil {
				slog.Error("state unavailable", "error", err)
				os.Exit(1)
			}
		}
	}()
	server := http.Server{Addr: "127.0.0.1:8080", Handler: s, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	slog.Info("listening", "origin", origin, "mode", mode)
	return server.ListenAndServe()
}
