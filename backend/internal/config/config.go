package config

import (
	"errors"
	"fmt"
	"os"
)

const (
	AuthModeAuthentik   = "authentik"
	AuthModeDevelopment = "development"
)

type Config struct {
	Address             string
	FrontendDir         string
	DatabasePath        string
	AuthMode            string
	DevelopmentAuth     bool
	DevelopmentUserID   string
	DevelopmentUsername string
	DevelopmentEmail    string
	DevelopmentName     string
}

func Load() (Config, error) {
	cfg := Config{
		Address:             envOrDefault("ADDR", ":8080"),
		FrontendDir:         envOrDefault("FRONTEND_DIR", "../frontend/dist"),
		DatabasePath:        envOrDefault("DATABASE_PATH", "../data/app.db"),
		AuthMode:            envOrDefault("AUTH_MODE", AuthModeAuthentik),
		DevelopmentAuth:     os.Getenv("ALLOW_INSECURE_DEV_AUTH") == "true",
		DevelopmentUserID:   envOrDefault("DEV_USER_ID", "local-development-user"),
		DevelopmentUsername: envOrDefault("DEV_USER_USERNAME", "developer"),
		DevelopmentEmail:    envOrDefault("DEV_USER_EMAIL", "developer@localhost"),
		DevelopmentName:     envOrDefault("DEV_USER_NAME", "Local Developer"),
	}

	if err := cfg.validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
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
