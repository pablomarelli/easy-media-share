package clientip_test

import (
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/pablomarelli/easy-media-share/backend/internal/clientip"
)

func TestResolverUsesDirectPeerAndIgnoresUntrustedForwarding(t *testing.T) {
	resolver := clientip.New(nil)
	request := httptest.NewRequest("GET", "/", nil)
	request.RemoteAddr = "[::ffff:192.0.2.10]:4321"
	request.Header.Set("X-Forwarded-For", "203.0.113.9")
	if got := resolver.ClientIP(request); got != "192.0.2.10" {
		t.Fatalf("unexpected direct client IP %q", got)
	}
}

func TestResolverWalksTrustedForwardingChainFromRight(t *testing.T) {
	resolver := clientip.New([]netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("192.168.0.0/16"),
	})
	request := httptest.NewRequest("GET", "/", nil)
	request.RemoteAddr = "10.0.0.2:4321"
	request.Header.Set("X-Forwarded-For", "198.51.100.99, 203.0.113.7, 192.168.1.2")
	if got := resolver.ClientIP(request); got != "203.0.113.7" {
		t.Fatalf("unexpected forwarded client IP %q", got)
	}
}

func TestResolverReadsEveryForwardedHeaderValue(t *testing.T) {
	resolver := clientip.New([]netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	request := httptest.NewRequest("GET", "/", nil)
	request.RemoteAddr = "10.0.0.2:4321"
	request.Header.Add("X-Forwarded-For", "198.51.100.99")
	request.Header.Add("X-Forwarded-For", "203.0.113.7")
	if got := resolver.ClientIP(request); got != "203.0.113.7" {
		t.Fatalf("earlier forwarded header overrode client IP: %q", got)
	}
}

func TestResolverFallsBackToPeerWhenEveryForwardedHopIsTrusted(t *testing.T) {
	resolver := clientip.New([]netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	request := httptest.NewRequest("GET", "/", nil)
	request.RemoteAddr = "10.0.0.2:4321"
	request.Header.Set("X-Forwarded-For", "10.0.0.3, 10.0.0.4")
	if got := resolver.ClientIP(request); got != "10.0.0.2" {
		t.Fatalf("unexpected all-trusted fallback %q", got)
	}
}

func TestResolverFallsBackSafelyForMalformedAddresses(t *testing.T) {
	resolver := clientip.New([]netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	request := httptest.NewRequest("GET", "/", nil)
	request.RemoteAddr = "10.0.0.2:4321"
	request.Header.Set("X-Forwarded-For", "malformed")
	if got := resolver.ClientIP(request); got != "10.0.0.2" {
		t.Fatalf("unexpected malformed-header fallback %q", got)
	}

	request.RemoteAddr = "malformed"
	if got := resolver.ClientIP(request); got != "unknown" {
		t.Fatalf("unexpected malformed-peer bucket %q", got)
	}
}
