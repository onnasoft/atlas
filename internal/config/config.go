// Package config lee la configuración de Atlas desde variables de entorno.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/onnasoft/atlas/internal/auth"
	"github.com/onnasoft/atlas/internal/crawler"
)

// Config es la configuración de arranque del servidor.
//
// Las variables se leen del entorno y, si no están definidas ahí, de un archivo .env
// en el directorio de trabajo (o de ATLAS_ENV_FILE). Ver .env.example.
//
// Variables de entorno:
//
//	ATLAS_ADDR                 dirección de escucha (por defecto :8080)
//	ATLAS_LOG_FORMAT           text (por defecto) o json
//	ATLAS_COOKIE_SECURE        true en producción (HTTPS): marca la cookie de sesión como Secure
//	ATLAS_ADMIN_USERNAME       usuario o correo del administrador inicial
//	ATLAS_ADMIN_PASSWORD_HASH  hash bcrypt de la contraseña (recomendado)
//	ATLAS_ADMIN_PASSWORD       contraseña en texto plano; se hashea al arrancar. Úsala solo en local.
//	ATLAS_NATS_URL             servidor NATS con JetStream (por defecto nats://127.0.0.1:4222)
//	ATLAS_CRAWL_ENABLED        true para arrancar el rastreador
//	ATLAS_CRAWL_USER_AGENT     User-Agent del rastreador
//	ATLAS_CRAWL_MAX_DEPTH      saltos máximos desde una semilla (por defecto 3)
//	ATLAS_CRAWL_MAX_PAGES_PER_HOST  páginas máximas por host (por defecto 1000)
//	ATLAS_CRAWL_DELAY          espera mínima entre peticiones a un host, p. ej. 1s (por defecto 1s)
//	ATLAS_CRAWL_WORKERS        tareas en paralelo (por defecto 4)
type Config struct {
	Addr         string
	LogFormat    string
	CookieSecure bool
	Admin        auth.Credentials

	NATSURL      string
	CrawlEnabled bool
	Crawl        crawler.Config
}

// Load lee la configuración del entorno y hashea la contraseña del administrador si viene en texto plano.
func Load() (Config, error) {
	if err := loadDotEnv(getenv("ATLAS_ENV_FILE", ".env")); err != nil {
		return Config{}, err
	}

	cfg := Config{
		Addr:      getenv("ATLAS_ADDR", ":8080"),
		LogFormat: getenv("ATLAS_LOG_FORMAT", "text"),
	}

	secure, err := getbool("ATLAS_COOKIE_SECURE")
	if err != nil {
		return Config{}, err
	}
	cfg.CookieSecure = secure

	cfg.NATSURL = getenv("ATLAS_NATS_URL", "nats://127.0.0.1:4222")
	crawlOn, err := getbool("ATLAS_CRAWL_ENABLED")
	if err != nil {
		return Config{}, err
	}
	cfg.CrawlEnabled = crawlOn
	cfg.Crawl, err = loadCrawl()
	if err != nil {
		return Config{}, err
	}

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

func loadCrawl() (crawler.Config, error) {
	c := crawler.Config{
		UserAgent: getenv("ATLAS_CRAWL_USER_AGENT", "AtlasBot/0.1 (+https://github.com/onnasoft/atlas)"),
	}

	var err error
	if c.MaxDepth, err = getint("ATLAS_CRAWL_MAX_DEPTH", 3); err != nil {
		return crawler.Config{}, err
	}
	if c.MaxPagesPerHost, err = getint("ATLAS_CRAWL_MAX_PAGES_PER_HOST", 1000); err != nil {
		return crawler.Config{}, err
	}
	if c.Workers, err = getint("ATLAS_CRAWL_WORKERS", 4); err != nil {
		return crawler.Config{}, err
	}
	if c.DelayPerHost, err = getduration("ATLAS_CRAWL_DELAY", time.Second); err != nil {
		return crawler.Config{}, err
	}
	return c, nil
}

func getint(key string, fallback int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s debe ser un entero no negativo, no %q", key, v)
	}
	return n, nil
}

func getduration(key string, fallback time.Duration) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%s debe ser una duración como 1s o 500ms, no %q", key, v)
	}
	return d, nil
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
