package clientip

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

type Resolver struct {
	trusted []netip.Prefix
}

func New(trusted []netip.Prefix) Resolver {
	return Resolver{trusted: append([]netip.Prefix(nil), trusted...)}
}

func (resolver Resolver) ClientIP(request *http.Request) string {
	peer, ok := parse(request.RemoteAddr)
	if !ok {
		return "unknown"
	}
	if !resolver.isTrusted(peer) {
		return peer.String()
	}
	forwarded := request.Header.Values("X-Forwarded-For")
	if len(forwarded) == 0 {
		return peer.String()
	}
	parts := strings.Split(strings.Join(forwarded, ","), ",")
	for index := len(parts) - 1; index >= 0; index-- {
		address, ok := parse(strings.TrimSpace(parts[index]))
		if !ok {
			return peer.String()
		}
		if !resolver.isTrusted(address) {
			return address.String()
		}
	}
	return peer.String()
}

func (resolver Resolver) isTrusted(address netip.Addr) bool {
	for _, prefix := range resolver.trusted {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

func parse(value string) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(value)
	if err != nil {
		host = value
	}
	address, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return address.WithZone("").Unmap(), true
}
