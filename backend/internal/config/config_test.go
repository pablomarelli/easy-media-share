package config

import "testing"

func TestDevelopmentAuthMustBeExplicitlyEnabled(t *testing.T) {
	t.Setenv("AUTH_MODE", AuthModeDevelopment)
	t.Setenv("ALLOW_INSECURE_DEV_AUTH", "false")

	if _, err := Load(); err == nil {
		t.Fatal("expected development auth configuration to be rejected")
	}
}

func TestAuthentikIsTheSecureDefault(t *testing.T) {
	t.Setenv("AUTH_MODE", "")
	t.Setenv("ALLOW_INSECURE_DEV_AUTH", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.AuthMode != AuthModeAuthentik {
		t.Fatalf("expected auth mode %q, got %q", AuthModeAuthentik, cfg.AuthMode)
	}
}

func TestUploadLimitsMustBePositive(t *testing.T) {
	t.Setenv("MAX_FILE_SIZE", "0")

	if _, err := Load(); err == nil {
		t.Fatal("expected an invalid upload limit to be rejected")
	}
}

func TestDefaultBatchAllowsOneHundredFiles(t *testing.T) {
	t.Setenv("MAX_FILES_PER_DROP", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.MaxFilesPerDrop != 100 {
		t.Fatalf("expected default batch limit 100, got %d", cfg.MaxFilesPerDrop)
	}
}
