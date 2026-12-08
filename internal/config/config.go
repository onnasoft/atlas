// Package config lee la configuración de Atlas desde atlas.yaml.
//
// La configuración no secreta vive en el YAML. Los secretos no van en el archivo: se escriben
// como ${NOMBRE_VARIABLE} y se resuelven desde el entorno, que puede venir de .env.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/onnasoft/atlas/internal/auth"
	"github.com/onnasoft/atlas/internal/crawler"
	"github.com/onnasoft/atlas/internal/embedding"
)

// DefaultFile es el archivo de configuración que se busca en el directorio de trabajo.
// ATLAS_CONFIG permite usar otra ruta.
const DefaultFile = "atlas.yaml"

// Config es la configuración de arranque del servidor, ya validada.
type Config struct {
	Addr         string
	LogFormat    string
	CookieSecure bool
	Admin        auth.Credentials

	NATSURL      string
	CrawlEnabled bool
	Crawl        crawler.Config

	StorageURL   string // vacío: no se usa el servicio de almacenamiento
	StorageToken string

	// Embeddings: Atlas calcula los vectores con este servicio (API de OpenAI). Vacío: no hay embeddings.
	Embeddings embedding.Config

	DatabaseURL string // PostgreSQL con el estado del rastreo; obligatorio si el rastreador está activo
}

// file refleja la estructura de atlas.yaml. Los valores por defecto se cargan antes de decodificar,
// así que cualquier clave omitida conserva su valor por defecto.
type file struct {
	Server struct {
		Addr         string `yaml:"addr"`
		LogFormat    string `yaml:"log_format"`
		CookieSecure bool   `yaml:"cookie_secure"`
	} `yaml:"server"`
	Admin struct {
		Username     string `yaml:"username"`
		PasswordHash string `yaml:"password_hash"`
		Password     string `yaml:"password"` // solo local: se hashea al arrancar
	} `yaml:"admin"`
	NATS struct {
		URL string `yaml:"url"`
	} `yaml:"nats"`
	Crawler struct {
		Enabled         bool   `yaml:"enabled"`
		UserAgent       string `yaml:"user_agent"`
		MaxDepth        int    `yaml:"max_depth"`
		MaxPagesPerHost int    `yaml:"max_pages_per_host"`
		Delay           string `yaml:"delay"`
		Workers         int    `yaml:"workers"`
		RevisitInterval string `yaml:"revisit_interval"`
		MaxAttempts     int    `yaml:"max_attempts"`
		Lease           string `yaml:"lease"`
		DispatchBatch   int    `yaml:"dispatch_batch"`
	} `yaml:"crawler"`
	Storage struct {
		URL   string `yaml:"url"`
		Token string `yaml:"token"`
	} `yaml:"storage"`
	Embeddings struct {
		BaseURL    string `yaml:"base_url"`
		APIKey     string `yaml:"api_key"`
		Model      string `yaml:"model"`
		Dimensions int    `yaml:"dimensions"`
		Timeout    string `yaml:"timeout"`
	} `yaml:"embeddings"`
	Database struct {
		URL string `yaml:"url"`
	} `yaml:"database"`
}

func defaultFile() file {
	var f file
	f.Server.Addr = ":8080"
	f.Server.LogFormat = "text"
	f.NATS.URL = "nats://127.0.0.1:4222"
	f.Crawler.UserAgent = "AtlasBot/0.1 (+https://github.com/onnasoft/atlas)"
	f.Crawler.MaxDepth = 3
	f.Crawler.MaxPagesPerHost = 1000
	f.Crawler.Delay = "1s"
	f.Crawler.Workers = 4
	f.Crawler.RevisitInterval = "24h"
	f.Crawler.MaxAttempts = 5
	f.Crawler.Lease = "5m"
	f.Crawler.DispatchBatch = 100
	f.Embeddings.Timeout = "60s"
	return f
}

// Load lee .env (si existe), luego atlas.yaml y devuelve la configuración validada.
// Si ATLAS_CONFIG no está definida y atlas.yaml no existe, se usan los valores por defecto.
func Load() (Config, error) {
	if err := loadDotEnv(getenv("ATLAS_ENV_FILE", ".env")); err != nil {
		return Config{}, err
	}

	path, explicit := os.LookupEnv("ATLAS_CONFIG")
	if !explicit {
		path = DefaultFile
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) && !explicit {
		data = nil
	} else if err != nil {
		return Config{}, fmt.Errorf("leyendo %s: %w", path, err)
	}
	return decode(data)
}

// decode interpreta el contenido de atlas.yaml. Sin contenido devuelve la configuración por defecto.
func decode(data []byte) (Config, error) {
	f := defaultFile()
	if len(data) > 0 {
		var root yaml.Node
		if err := yaml.Unmarshal(data, &root); err != nil {
			return Config{}, fmt.Errorf("atlas.yaml: %w", err)
		}
		if err := expandNode(&root); err != nil {
			return Config{}, err
		}
		if err := root.Decode(&f); err != nil {
			return Config{}, fmt.Errorf("atlas.yaml: %w", err)
		}
	}
	return f.toConfig()
}

func (f file) toConfig() (Config, error) {
	cfg := Config{
		Addr:         f.Server.Addr,
		LogFormat:    f.Server.LogFormat,
		CookieSecure: f.Server.CookieSecure,
		NATSURL:      f.NATS.URL,
		CrawlEnabled: f.Crawler.Enabled,
		StorageURL:   strings.TrimSpace(f.Storage.URL),
		StorageToken: strings.TrimSpace(f.Storage.Token),
		DatabaseURL:  strings.TrimSpace(f.Database.URL),
	}

	if cfg.StorageURL != "" && cfg.StorageToken == "" {
		return Config{}, errors.New("storage.url requiere storage.token (usa ${ATLAS_STORAGE_TOKEN})")
	}
	embTimeout, err := parseDuration("embeddings.timeout", f.Embeddings.Timeout)
	if err != nil {
		return Config{}, err
	}
	cfg.Embeddings = embedding.Config{
		BaseURL:    strings.TrimSpace(f.Embeddings.BaseURL),
		APIKey:     strings.TrimSpace(f.Embeddings.APIKey),
		Model:      strings.TrimSpace(f.Embeddings.Model),
		Dimensions: f.Embeddings.Dimensions,
		Timeout:    embTimeout,
	}
	if cfg.Embeddings.BaseURL != "" {
		if err := cfg.Embeddings.Validate(); err != nil {
			return Config{}, fmt.Errorf("%w (usa ${ATLAS_EMBEDDINGS_API_KEY} para api_key)", err)
		}
	}
	if cfg.StorageURL != "" && cfg.Embeddings.BaseURL == "" {
		return Config{}, errors.New("storage.url requiere embeddings.base_url: los vectores los calcula Atlas, no el almacenamiento")
	}
	if f.Crawler.MaxDepth < 0 || f.Crawler.MaxPagesPerHost < 0 || f.Crawler.Workers < 0 {
		return Config{}, errors.New("crawler: max_depth, max_pages_per_host y workers no pueden ser negativos")
	}
	if f.Crawler.MaxAttempts < 1 || f.Crawler.DispatchBatch < 1 {
		return Config{}, errors.New("crawler: max_attempts y dispatch_batch deben ser al menos 1")
	}
	delay, err := parseDuration("crawler.delay", f.Crawler.Delay)
	if err != nil {
		return Config{}, err
	}
	revisit, err := parseDuration("crawler.revisit_interval", f.Crawler.RevisitInterval)
	if err != nil {
		return Config{}, err
	}
	lease, err := parseDuration("crawler.lease", f.Crawler.Lease)
	if err != nil {
		return Config{}, err
	}
	if revisit <= 0 || lease <= 0 {
		return Config{}, errors.New("crawler: revisit_interval y lease deben ser mayores que cero")
	}
	cfg.Crawl = crawler.Config{
		UserAgent:       f.Crawler.UserAgent,
		MaxDepth:        f.Crawler.MaxDepth,
		MaxPagesPerHost: f.Crawler.MaxPagesPerHost,
		DelayPerHost:    delay,
		Workers:         f.Crawler.Workers,
		RevisitInterval: revisit,
		MaxAttempts:     f.Crawler.MaxAttempts,
		Lease:           lease,
		DispatchBatch:   f.Crawler.DispatchBatch,
	}
	if cfg.CrawlEnabled && cfg.DatabaseURL == "" {
		return Config{}, errors.New("crawler.enabled requiere database.url (usa ${ATLAS_DATABASE_URL})")
	}

	cfg.Admin.Username = strings.TrimSpace(f.Admin.Username)
	cfg.Admin.PasswordHash = strings.TrimSpace(f.Admin.PasswordHash)
	if cfg.Admin.PasswordHash == "" && f.Admin.Password != "" {
		hash, err := auth.HashPassword(f.Admin.Password)
		if err != nil {
			return Config{}, fmt.Errorf("admin.password: %w", err)
		}
		cfg.Admin.PasswordHash = hash
	}
	return cfg, nil
}

func parseDuration(field, v string) (time.Duration, error) {
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%s debe ser una duración como 1s o 500ms, no %q", field, v)
	}
	return d, nil
}

// refPattern reconoce referencias ${NOMBRE} a variables de entorno. Los valores que solo contienen
// "$" (como un hash bcrypt) no se tocan.
var refPattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// expandNode sustituye ${VAR} por el valor de la variable en todos los valores escalares del YAML.
// Una variable sin definir se sustituye por cadena vacía, así que un secreto opcional no es un error.
func expandNode(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		n.Value = refPattern.ReplaceAllStringFunc(n.Value, func(ref string) string {
			return os.Getenv(refPattern.FindStringSubmatch(ref)[1])
		})
		return nil
	}
	for _, c := range n.Content {
		if err := expandNode(c); err != nil {
			return err
		}
	}
	return nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
