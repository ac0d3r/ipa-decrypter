package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ac0d3r/ipa-decrypter/internal/api"
	"github.com/ac0d3r/ipa-decrypter/internal/config"
	"github.com/ac0d3r/ipa-decrypter/internal/db"
	"github.com/ac0d3r/ipa-decrypter/internal/logger"
	"github.com/ac0d3r/ipa-decrypter/internal/services"
)

// version is set at link time: -ldflags "-X main.version=<tag>".
var version = "dev"

func main() {
	logger.Init()
	log := logger.WithComponent("server")

	cfg, err := config.Load()
	if err != nil {
		log.WithError(err).Fatal("load config failed")
	}
	database, err := db.Open(cfg.DBPath)
	if err != nil {
		log.WithError(err).Fatal("open database failed")
	}
	defer func() { _ = database.Close() }()

	svc := services.NewRegistry(cfg, database)
	if err := svc.Auth.EnsureBootstrapAdmin(); err != nil {
		log.WithError(err).Error("bootstrap admin failed")
		return
	}
	svc.Tasks.RecoverInterrupted()

	srv := &api.Server{Registry: svc, WebDir: cfg.WebDir, Version: version}
	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Engine(),
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
	}()

	log.WithFields(map[string]any{"listen": cfg.ListenAddr, "data": cfg.DataDir, "version": version}).Info("ipa-decrypter starting")
	if err := httpServer.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.WithError(err).Error("http server stopped")
		return
	}
	log.Info("ipa-decrypter stopped")
}
