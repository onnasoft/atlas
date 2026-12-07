// Package crawler descubre, descarga y encola las URLs que Atlas debe procesar.
// La cola de trabajo vive en NATS JetStream (frontier.go); el resto del paquete
// decide qué URLs entran a la cola y qué se hace con cada una.
package crawler

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
)

// Normalize devuelve la forma canónica de una URL http(s): esquema y host en minúsculas,
// sin puerto por defecto, sin fragmento ni credenciales, con la ruta limpia y los parámetros
// de la consulta ordenados. Dos URLs que se normalizan igual son la misma página para Atlas.
func Normalize(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, err
	}

	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("esquema no soportado %q", u.Scheme)
	}

	host := strings.ToLower(u.Hostname())
	if host == "" {
		return nil, errors.New("URL sin host")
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

// cleanPath resuelve "." y ".." y conserva la barra final, que en algunos sitios distingue recursos.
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
