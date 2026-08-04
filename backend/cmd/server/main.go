package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
	"github.com/pablomarelli/easy-media-share/backend/internal/config"
	"github.com/pablomarelli/easy-media-share/backend/internal/database"
	"github.com/pablomarelli/easy-media-share/backend/internal/httpserver"
	"github.com/pablomarelli/easy-media-share/backend/internal/users"
)

var version = "dev"

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}

	db, err := database.Open(context.Background(), cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer db.Close()

	userRepository := users.NewRepository(db)
	var identityResolver auth.Resolver = auth.AuthentikResolver{}
	if cfg.AuthMode == config.AuthModeDevelopment {
		identityResolver = auth.DevelopmentResolver{Identity: users.Identity{
			ExternalID:  cfg.DevelopmentUserID,
			Username:    cfg.DevelopmentUsername,
			Email:       cfg.DevelopmentEmail,
			DisplayName: cfg.DevelopmentName,
		}}
	}
	authenticate := auth.RequireUser(identityResolver, userRepository)

	frontend := os.DirFS(cfg.FrontendDir)
	if _, err := fs.Stat(frontend, "index.html"); err != nil {
		slog.Warn("frontend build not found; use the Vite server during development", "directory", cfg.FrontendDir)
	}

	server := &http.Server{
		Addr:              cfg.Address,
		Handler:           httpserver.New(frontend, version, authenticate),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	result := make(chan error, 1)
	go func() {
		slog.Info("server listening", "address", cfg.Address, "version", version)
		result <- server.ListenAndServe()
	}()

	select {
	case err := <-result:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	shutdownContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	return server.Shutdown(shutdownContext)
}
