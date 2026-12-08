package crawler

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"
)

// ErrNotPublic indica que el host apunta a una dirección que no es pública (localhost, red privada, loopback).
var ErrNotPublic = errors.New("the domain must be a public host")

// ErrUnresolvable indica que el nombre del host no resuelve a ninguna dirección.
var ErrUnresolvable = errors.New("the domain does not resolve")

// CheckPublicHost rechaza hosts que no son públicos: localhost, direcciones privadas, de loopback o
// link-local, y nombres que resuelven a alguna de ellas. Impide usar el rastreador para llegar a la
// red interna desde el panel.
func CheckPublicHost(ctx context.Context, host string) error {
	name := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		name = h
	}
	name = strings.Trim(strings.ToLower(name), "[]")
	if name == "" || name == "localhost" || strings.HasSuffix(name, ".localhost") {
		return ErrNotPublic
	}
	if ip, err := netip.ParseAddr(name); err == nil {
		if !publicAddr(ip) {
			return ErrNotPublic
		}
		return nil
	}

	lookup, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(lookup, "ip", name)
	if err != nil || len(addrs) == 0 {
		return ErrUnresolvable
	}
	for _, a := range addrs {
		if !publicAddr(a) {
			return ErrNotPublic
		}
	}
	return nil
}

func publicAddr(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsValid() && !(a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() ||
		a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast() || a.IsMulticast() || a.IsUnspecified())
}
