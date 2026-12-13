package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/finn-freitag/cellularbox/docs"
	"github.com/finn-freitag/cellularbox/internal/api"
	"github.com/finn-freitag/cellularbox/internal/auth"
	"github.com/finn-freitag/cellularbox/internal/config"
	"github.com/finn-freitag/cellularbox/internal/events"
	"github.com/finn-freitag/cellularbox/internal/phonehub"
	"github.com/finn-freitag/cellularbox/internal/store"
	"github.com/finn-freitag/cellularbox/internal/version"
	"github.com/finn-freitag/cellularbox/internal/webhooks"
)

func main() {
	cfg, err := config.FromEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "configuration error: %v\n", err)
		os.Exit(1)
	}

	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(runHealthcheck(cfg.ListenAddr))
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		slog.Error("open database", "err", err, "path", cfg.DBPath)
		os.Exit(1)
	}
	defer st.Close()

	ctx := context.Background()
	if cfg.AllowSignupInit != nil {
		_ = st.SetAllowRegistration(ctx, *cfg.AllowSignupInit)
	}

	if cfg.AdminEmail != "" && cfg.AdminPassword != "" {
		if count, err := st.CountUsers(ctx); err == nil && count == 0 {
			hash, hErr := auth.HashPassword(cfg.AdminPassword)
			if hErr != nil {
				slog.Error("invalid CELLULARBOX_ADMIN_PASSWORD", "err", hErr)
				os.Exit(1)
			}
			if _, cErr := st.CreateInitialAdmin(ctx, cfg.AdminEmail, "Admin", hash); cErr == nil {
				slog.Info("bootstrapped initial admin user", "email", cfg.AdminEmail)
			}
		}
	}

	ev := events.NewBroker()
	wh := webhooks.NewDispatcher(st, ev, cfg.MediaDir, cfg.PublicURL)
	wh.SetAllowPrivateTargets(cfg.WebhookAllowPrivate)
	if cfg.WebhookAllowPrivate {
		slog.Warn("webhooks may target private/loopback addresses (CELLULARBOX_WEBHOOK_ALLOW_PRIVATE=true); only use this when all users are trusted")
	}
	defer wh.Close()

	hub := phonehub.NewHub(st, ev, wh)
	defer hub.Close()

	srvHandler, err := api.NewServer(cfg, st, ev, wh, hub, docs.OpenAPIYAML)
	if err != nil {
		slog.Error("init server", "err", err)
		os.Exit(1)
	}

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srvHandler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	go func() {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
		<-sigCh
		slog.Info("shutting down CellularBox")
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutCtx)
	}()

	slog.Info("CellularBox dashboard listening", "addr", cfg.ListenAddr, "version", version.Version, "db", cfg.DBPath)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("http server stopped", "err", err)
		os.Exit(1)
	}
}

func runHealthcheck(listenAddr string) int {
	addr := listenAddr
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	} else if strings.HasPrefix(addr, "0.0.0.0:") {
		addr = "127.0.0.1:" + strings.TrimPrefix(addr, "0.0.0.0:")
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + "/api/healthz")
	if err != nil {
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return 0
	}
	return 1
}
