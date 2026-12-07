// Package config lee la configuración de Atlas desde variables de entorno.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/onnasoft/atlas/internal/auth"
)

// Config es la configuración de arranque del servidor.
//
// Variables de entorno:
//
//	ATLAS_ADDR                 dirección de escucha (por defecto :8080)
//	ATLAS_LOG_FORMAT           text (por defecto) o json
//	ATLAS_COOKIE_SECURE        true en producción (HTTPS): marca la cookie de sesión como Secure
//	ATLAS_ADMIN_USERNAME       usuario o correo del administrador inicial
//	ATLAS_ADMIN_PASSWORD_HASH  hash bcrypt de la contraseña (recomendado)
//	ATLAS_ADMIN_PASSWORD       contraseña en texto plano; se hashea al arrancar. Úsala solo en local.
type Config struct {
	Addr         string
	LogFormat    string
	CookieSecure bool
	Admin        auth.Credentials
}

// Load lee la configuración del entorno y hashea la contraseña del administrador si viene en texto plano.
func Load() (Config, error) {
	cfg := Config{
		Addr:      getenv("ATLAS_ADDR", ":8080"),
		LogFormat: getenv("ATLAS_LOG_FORMAT", "text"),
	}

	secure, err := getbool("ATLAS_COOKIE_SECURE")
	if err != nil {
		return Config{}, err
	}
	cfg.CookieSecure = secure

	cfg.Admin.Username = strings.TrimSpace(os.Getenv("ATLAS_ADMIN_USERNAME"))
	cfg.Admin.PasswordHash = strings.TrimSpace(os.Getenv("ATLAS_ADMIN_PASSWORD_HASH"))
	if cfg.Admin.PasswordHash == "" {
		if plain := os.Getenv("ATLAS_ADMIN_PASSWORD"); plain != "" {
			hash, err := auth.HashPassword(plain)
			if err != nil {
				return Config{}, fmt.Errorf("ATLAS_ADMIN_PASSWORD: %w", err)
			}
			cfg.Admin.PasswordHash = hash
		}
	}

	return cfg, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getbool(key string) (bool, error) {
	v := os.Getenv(key)
	if v == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return false, fmt.Errorf("%s debe ser true o false, no %q", key, v)
	}
	return b, nil
}
