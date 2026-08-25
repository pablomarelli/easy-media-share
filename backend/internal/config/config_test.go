package config

import (
	"net/netip"
	"testing"
	"time"
)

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

func TestDownloadConcurrencyDefaultsAndOverrides(t *testing.T) {
	t.Setenv("MAX_CONCURRENT_FILE_DOWNLOADS_PER_IP", "")
	t.Setenv("MAX_CONCURRENT_ZIP_DOWNLOADS_PER_IP", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load defaults: %v", err)
	}
	if cfg.MaxConcurrentFileDownloadsPerIP != 4 || cfg.MaxConcurrentZIPDownloadsPerIP != 1 {
		t.Fatalf("unexpected download defaults: %#v", cfg)
	}

	t.Setenv("MAX_CONCURRENT_FILE_DOWNLOADS_PER_IP", "6")
	t.Setenv("MAX_CONCURRENT_ZIP_DOWNLOADS_PER_IP", "2")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("load overrides: %v", err)
	}
	if cfg.MaxConcurrentFileDownloadsPerIP != 6 || cfg.MaxConcurrentZIPDownloadsPerIP != 2 {
		t.Fatalf("unexpected download overrides: %#v", cfg)
	}
}

func TestDownloadConcurrencyMustBePositive(t *testing.T) {
	t.Setenv("MAX_CONCURRENT_FILE_DOWNLOADS_PER_IP", "0")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid file download limit")
	}
	t.Setenv("MAX_CONCURRENT_FILE_DOWNLOADS_PER_IP", "4")
	t.Setenv("MAX_CONCURRENT_ZIP_DOWNLOADS_PER_IP", "invalid")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid ZIP download limit")
	}
}

func TestTrustedProxyCIDRs(t *testing.T) {
	t.Setenv("TRUSTED_PROXY_CIDRS", " 10.0.0.0/8, 2001:db8::/32 ")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load trusted proxies: %v", err)
	}
	want := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("2001:db8::/32")}
	if len(cfg.TrustedProxyCIDRs) != len(want) || cfg.TrustedProxyCIDRs[0] != want[0] || cfg.TrustedProxyCIDRs[1] != want[1] {
		t.Fatalf("unexpected trusted proxies: %v", cfg.TrustedProxyCIDRs)
	}

	t.Setenv("TRUSTED_PROXY_CIDRS", "not-a-cidr")
	if _, err := Load(); err == nil {
		t.Fatal("expected malformed trusted proxy CIDR")
	}
}

func TestShareCleanupIntervalMustBePositive(t *testing.T) {
	t.Setenv("SHARE_CLEANUP_INTERVAL", "0s")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid share cleanup interval")
	}
}

func TestUploadCleanupIntervalDefaultsAndMustBePositive(t *testing.T) {
	t.Setenv("ABANDONED_UPLOAD_AGE", "")
	t.Setenv("UPLOAD_CLEANUP_INTERVAL", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("load upload cleanup default: %v", err)
	}
	if cfg.UploadCleanupInterval != 15*time.Minute {
		t.Fatalf("unexpected upload cleanup interval %s", cfg.UploadCleanupInterval)
	}
	if cfg.AbandonedUploadAge != 24*time.Hour {
		t.Fatalf("unexpected abandoned upload age %s", cfg.AbandonedUploadAge)
	}
	t.Setenv("UPLOAD_CLEANUP_INTERVAL", "0s")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid upload cleanup interval")
	}
}
