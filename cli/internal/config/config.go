package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

var ErrNotConfigured = errors.New("not logged in; run 'ems login --server <url> --token <token>'")

type Config struct {
	Server string `json:"server"`
	Token  string `json:"token"`
}

func Dir() (string, error) {
	if override := strings.TrimSpace(os.Getenv("EMS_CONFIG_DIR")); override != "" {
		return override, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve config directory: %w", err)
	}
	return filepath.Join(base, "easy-media-share"), nil
}

func FilePath() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

func NormalizeServer(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("server URL is required")
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "https://" + trimmed
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", fmt.Errorf("invalid server URL %q", raw)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("unsupported server scheme %q", parsed.Scheme)
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

func Save(cfg Config) error {
	server, err := NormalizeServer(cfg.Server)
	if err != nil {
		return err
	}
	token := strings.TrimSpace(cfg.Token)
	if token == "" {
		return errors.New("token is required")
	}
	path, err := FilePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	data, err := json.MarshalIndent(Config{Server: server, Token: token}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

func Load() (Config, error) {
	cfg := Config{}
	path, err := FilePath()
	if err == nil {
		if data, readErr := os.ReadFile(path); readErr == nil {
			if err := json.Unmarshal(data, &cfg); err != nil {
				return Config{}, fmt.Errorf("parse config %s: %w", path, err)
			}
		} else if !errors.Is(readErr, os.ErrNotExist) {
			return Config{}, fmt.Errorf("read config %s: %w", path, readErr)
		}
	}

	if envServer := strings.TrimSpace(os.Getenv("EMS_SERVER")); envServer != "" {
		cfg.Server = envServer
	}
	if envToken := strings.TrimSpace(os.Getenv("EMS_TOKEN")); envToken != "" {
		cfg.Token = envToken
	}

	if cfg.Server == "" || cfg.Token == "" {
		return Config{}, ErrNotConfigured
	}
	server, err := NormalizeServer(cfg.Server)
	if err != nil {
		return Config{}, err
	}
	cfg.Server = server
	cfg.Token = strings.TrimSpace(cfg.Token)
	return cfg, nil
}

func Remove() error {
	path, err := FilePath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove config: %w", err)
	}
	return nil
}
