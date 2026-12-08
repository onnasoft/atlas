// Package crawler discovers, downloads and queues the URLs that Atlas must process.
// The work queue lives in NATS JetStream (frontier.go); the rest of the package
// decides which URLs enter the queue and what is done with each one.
package crawler

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
)

// Normalize returns the canonical form of an http(s) URL: scheme and host in lowercase,
// no default port, no fragment or credentials, a clean path and sorted query parameters.
// Two URLs that normalize to the same value are the same page for Atlas.
func Normalize(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, err
	}

	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("unsupported scheme %q", u.Scheme)
	}

	host := strings.ToLower(u.Hostname())
	if host == "" {
		return nil, errors.New("URL without host")
	}
	port := u.Port()
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") { // IPv6
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}

	u.Host = host
	u.User = nil
	u.Fragment = ""
	u.RawFragment = ""
	u.RawPath = ""
	u.Path = cleanPath(u.Path)
	u.RawQuery = u.Query().Encode()
	return u, nil
}

// cleanPath resolves "." and ".." and keeps the trailing slash, which on some sites distinguishes resources.
func cleanPath(p string) string {
	if p == "" {
		return "/"
	}
	trailing := strings.HasSuffix(p, "/")
	p = path.Clean("/" + p)
	if trailing && p != "/" {
		p += "/"
	}
	return p
}
