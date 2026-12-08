package crawler

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"
)

// ErrNotPublic reports that the host points to an address that is not public (localhost, private network, loopback).
var ErrNotPublic = errors.New("the domain must be a public host")

// ErrUnresolvable reports that the host name does not resolve to any address.
var ErrUnresolvable = errors.New("the domain does not resolve")

// CheckPublicHost rejects hosts that are not public: localhost, private, loopback or link-local
// addresses, and names that resolve to any of them. It prevents using the crawler to reach the
// internal network from the admin panel.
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
