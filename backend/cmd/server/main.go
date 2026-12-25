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
	"sync"
	"syscall"
	"time"

	"github.com/pablomarelli/easy-media-share/backend/internal/auth"
	"github.com/pablomarelli/easy-media-share/backend/internal/clientip"
	"github.com/pablomarelli/easy-media-share/backend/internal/config"
	"github.com/pablomarelli/easy-media-share/backend/internal/database"
	"github.com/pablomarelli/easy-media-share/backend/internal/httpserver"
	"github.com/pablomarelli/easy-media-share/backend/internal/shares"
	"github.com/pablomarelli/easy-media-share/backend/internal/tokens"
	"github.com/pablomarelli/easy-media-share/backend/internal/uploads"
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
	tokenService := tokens.New(db)
	var identityResolver auth.Resolver = auth.AuthentikResolver{}
	if cfg.AuthMode == config.AuthModeDevelopment {
		identityResolver = auth.DevelopmentResolver{Identity: users.Identity{
			ExternalID:  cfg.DevelopmentUserID,
			Username:    cfg.DevelopmentUsername,
			Email:       cfg.DevelopmentEmail,
			DisplayName: cfg.DevelopmentName,
		}}
	}
	authenticate := auth.RequireUserWithTokens(identityResolver, userRepository, tokenService)
	shareService := shares.New(db, shares.Limits{
		MaxFileSize:  cfg.MaxFileSize,
		MaxBatchSize: cfg.MaxDropSize,
		MaxFiles:     cfg.MaxFilesPerDrop,
	})
	uploadService, err := uploads.New(cfg.UploadDir, uploads.Limits{
		MaxFileSize:     cfg.MaxFileSize,
		MaxDropSize:     cfg.MaxDropSize,
		MaxFilesPerDrop: cfg.MaxFilesPerDrop,
		ChunkSize:       cfg.UploadChunkSize,
	}, cfg.AbandonedUploadAge, shareService)
	if err != nil {
		return err
	}

	frontend := os.DirFS(cfg.FrontendDir)
	if _, err := fs.Stat(frontend, "index.html"); err != nil {
		slog.Warn("frontend build not found; use the Vite server during development", "directory", cfg.FrontendDir)
	}
	clientIPs := clientip.New(cfg.TrustedProxyCIDRs)

	server := &http.Server{
		Addr: cfg.Address,
		Handler: httpserver.New(frontend, version, authenticate, uploadService, uploadService.ConfigHandler, shares.NewHandler(
			shareService,
			cfg.UploadDir,
			shares.WithDownloadConcurrency(cfg.MaxConcurrentFileDownloadsPerIP, cfg.MaxConcurrentZIPDownloadsPerIP),
			shares.WithClientIPResolver(clientIPs.ClientIP),
		), httpserver.WithTokenHandler(tokens.NewHandler(tokenService))),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		cleanupUploads(ctx, uploadService, cfg.UploadCleanupInterval)
	}()
	go func() {
		defer workers.Done()
		cleanupShares(ctx, uploadService, cfg.ShareCleanupInterval)
	}()

	result := make(chan error, 1)
	go func() {
		slog.Info("server listening", "address", cfg.Address, "version", version)
		result <- server.ListenAndServe()
	}()

	var serverErr, shutdownErr error
	select {
	case err := <-result:
		if !errors.Is(err, http.ErrServerClosed) {
			serverErr = err
		}
	case <-ctx.Done():
		shutdownContext, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		shutdownErr = server.Shutdown(shutdownContext)
		cancel()
	}
	stop()
	workers.Wait()
	return errors.Join(serverErr, shutdownErr)
}

func cleanupShares(ctx context.Context, service *uploads.Service, interval time.Duration) {
	if err := service.CleanupShares(ctx); err != nil {
		slog.Error("clean queued shares", "error", err)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := service.CleanupShares(ctx); err != nil {
				slog.Error("clean queued shares", "error", err)
			}
		}
	}
}

func cleanupUploads(ctx context.Context, service *uploads.Service, interval time.Duration) {
	if err := service.CleanupAbandoned(ctx); err != nil {
		slog.Error("clean abandoned uploads", "error", err)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := service.CleanupAbandoned(ctx); err != nil {
				slog.Error("clean abandoned uploads", "error", err)
			}
		}
	}
}
