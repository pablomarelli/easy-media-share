package config

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	AuthModeAuthentik   = "authentik"
	AuthModeDevelopment = "development"
)

type Config struct {
	Address                         string
	FrontendDir                     string
	DatabasePath                    string
	UploadDir                       string
	MaxFileSize                     int64
	MaxDropSize                     int64
	MaxFilesPerDrop                 int
	UploadChunkSize                 int64
	AbandonedUploadAge              time.Duration
	UploadCleanupInterval           time.Duration
	ShareCleanupInterval            time.Duration
	MaxConcurrentFileDownloadsPerIP int
	MaxConcurrentZIPDownloadsPerIP  int
	TrustedProxyCIDRs               []netip.Prefix
	AuthMode                        string
	DevelopmentAuth                 bool
	DevelopmentUserID               string
	DevelopmentUsername             string
	DevelopmentEmail                string
	DevelopmentName                 string
}

func Load() (Config, error) {
	maxFileSize, err := positiveInt64("MAX_FILE_SIZE", 5*1024*1024*1024)
	if err != nil {
		return Config{}, err
	}
	maxDropSize, err := positiveInt64("MAX_DROP_SIZE", 20*1024*1024*1024)
	if err != nil {
		return Config{}, err
	}
	maxFilesPerDrop, err := positiveInt("MAX_FILES_PER_DROP", 100)
	if err != nil {
		return Config{}, err
	}
	uploadChunkSize, err := positiveInt64("UPLOAD_CHUNK_SIZE", 5*1024*1024)
	if err != nil {
		return Config{}, err
	}
	abandonedUploadAge, err := positiveDuration("ABANDONED_UPLOAD_AGE", 24*time.Hour)
	if err != nil {
		return Config{}, err
	}
	uploadCleanupInterval, err := positiveDuration("UPLOAD_CLEANUP_INTERVAL", 15*time.Minute)
	if err != nil {
		return Config{}, err
	}
	shareCleanupInterval, err := positiveDuration("SHARE_CLEANUP_INTERVAL", time.Minute)
	if err != nil {
		return Config{}, err
	}
	maxConcurrentFileDownloads, err := positiveInt("MAX_CONCURRENT_FILE_DOWNLOADS_PER_IP", 4)
	if err != nil {
		return Config{}, err
	}
	maxConcurrentZIPDownloads, err := positiveInt("MAX_CONCURRENT_ZIP_DOWNLOADS_PER_IP", 1)
	if err != nil {
		return Config{}, err
	}
	trustedProxyCIDRs, err := prefixes("TRUSTED_PROXY_CIDRS")
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		Address:                         envOrDefault("ADDR", ":8080"),
		FrontendDir:                     envOrDefault("FRONTEND_DIR", "../frontend/dist"),
		DatabasePath:                    envOrDefault("DATABASE_PATH", "../data/app.db"),
		UploadDir:                       envOrDefault("UPLOAD_DIR", "../data/uploads"),
		MaxFileSize:                     maxFileSize,
		MaxDropSize:                     maxDropSize,
		MaxFilesPerDrop:                 maxFilesPerDrop,
		UploadChunkSize:                 uploadChunkSize,
		AbandonedUploadAge:              abandonedUploadAge,
		UploadCleanupInterval:           uploadCleanupInterval,
		ShareCleanupInterval:            shareCleanupInterval,
		MaxConcurrentFileDownloadsPerIP: maxConcurrentFileDownloads,
		MaxConcurrentZIPDownloadsPerIP:  maxConcurrentZIPDownloads,
		TrustedProxyCIDRs:               trustedProxyCIDRs,
		AuthMode:                        envOrDefault("AUTH_MODE", AuthModeAuthentik),
		DevelopmentAuth:                 os.Getenv("ALLOW_INSECURE_DEV_AUTH") == "true",
		DevelopmentUserID:               envOrDefault("DEV_USER_ID", "local-development-user"),
		DevelopmentUsername:             envOrDefault("DEV_USER_USERNAME", "developer"),
		DevelopmentEmail:                envOrDefault("DEV_USER_EMAIL", "developer@localhost"),
		DevelopmentName:                 envOrDefault("DEV_USER_NAME", "Local Developer"),
	}

	if err := cfg.validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func prefixes(name string) ([]netip.Prefix, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return nil, nil
	}
	parts := strings.Split(value, ",")
	result := make([]netip.Prefix, 0, len(parts))
	for _, part := range parts {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(part))
		if err != nil {
			return nil, fmt.Errorf("%s must contain valid comma-separated CIDRs", name)
		}
		result = append(result, prefix.Masked())
	}
	return result, nil
}

func positiveInt64(name string, fallback int64) (int64, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return parsed, nil
}

func positiveInt(name string, fallback int) (int, error) {
	value, err := positiveInt64(name, int64(fallback))
	return int(value), err
}

func positiveDuration(name string, fallback time.Duration) (time.Duration, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", name)
	}
	return parsed, nil
}

func (cfg Config) validate() error {
	switch cfg.AuthMode {
	case AuthModeAuthentik:
		return nil
	case AuthModeDevelopment:
		if !cfg.DevelopmentAuth {
			return errors.New("development auth requires ALLOW_INSECURE_DEV_AUTH=true")
		}
		if cfg.DevelopmentUserID == "" || cfg.DevelopmentUsername == "" || cfg.DevelopmentEmail == "" {
			return errors.New("development user ID, username, and email must not be empty")
		}
		return nil
	default:
		return fmt.Errorf("unsupported AUTH_MODE %q", cfg.AuthMode)
	}
}

func envOrDefault(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}

	return fallback
}
