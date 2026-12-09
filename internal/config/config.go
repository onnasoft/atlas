// Package config reads Atlas's configuration from atlas.yaml.
//
// Non-secret configuration lives in the YAML. Secrets do not go in the file: they are written
// as ${VARIABLE_NAME} and are resolved from the environment, which can come from .env.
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
)

// DefaultFile is the configuration file looked up in the working directory.
// ATLAS_CONFIG allows using another path.
const DefaultFile = "atlas.yaml"

// Config is the server's startup configuration, already validated.
type Config struct {
	Addr         string
	LogFormat    string
	CookieSecure bool
	Admin        auth.Credentials

	NATSURL      string
	CrawlEnabled bool
	Crawl        crawler.Config
	CrawlBrowser CrawlBrowser // rendering with JavaScript via browser-worker

	StorageURL   string // empty: the storage service is not used
	StorageToken string

	MCPToken string // empty: the MCP endpoint for agents is not available

	DatabaseURL string // PostgreSQL with the crawl state; required if the crawler is enabled

	Assistant AssistantConfig // proposes evaluation queries with a language model
}

// file mirrors the structure of atlas.yaml. Default values are loaded before decoding,
// so any omitted key keeps its default value.
type file struct {
	Server struct {
		Addr         string `yaml:"addr"`
		LogFormat    string `yaml:"log_format"`
		CookieSecure bool   `yaml:"cookie_secure"`
	} `yaml:"server"`
	Admin struct {
		Username     string `yaml:"username"`
		PasswordHash string `yaml:"password_hash"`
		Password     string `yaml:"password"` // local only: hashed at startup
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
		SkipQueryURLs   bool   `yaml:"skip_query_urls"`
		Browser         struct {
			Enabled     bool   `yaml:"enabled"`
			Subject     string `yaml:"subject"`
			Timeout     string `yaml:"timeout"`
			Probes      int    `yaml:"probes"`
			ReviseAfter string `yaml:"revise_after"`
		} `yaml:"browser"`
	} `yaml:"crawler"`
	Storage struct {
		URL   string `yaml:"url"`
		Token string `yaml:"token"`
	} `yaml:"storage"`
	MCP struct {
		Token string `yaml:"token"`
	} `yaml:"mcp"`
	Database struct {
		URL string `yaml:"url"`
	} `yaml:"database"`
	Assistant struct {
		URL            string   `yaml:"url"`
		APIKey         string   `yaml:"api_key"`
		Model          string   `yaml:"model"`
		SampleSize     int      `yaml:"sample_size"`
		Queries        int      `yaml:"queries"`
		Review         string   `yaml:"review"`
		SensitiveTerms []string `yaml:"sensitive_terms"`
	} `yaml:"assistant"`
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
	f.Assistant.SampleSize = 10
	f.Assistant.Queries = 30
	return f
}

// Load reads .env (if it exists), then atlas.yaml, and returns the validated configuration.
// If ATLAS_CONFIG is not set and atlas.yaml does not exist, the default values are used.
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

// decode parses the content of atlas.yaml. With no content it returns the default configuration.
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
		MCPToken:     strings.TrimSpace(f.MCP.Token),
		DatabaseURL:  strings.TrimSpace(f.Database.URL),
	}
	cfg.Assistant = AssistantConfig{
		URL:            strings.TrimSpace(f.Assistant.URL),
		APIKey:         strings.TrimSpace(f.Assistant.APIKey),
		Model:          strings.TrimSpace(f.Assistant.Model),
		SampleSize:     f.Assistant.SampleSize,
		Queries:        f.Assistant.Queries,
		Review:         strings.TrimSpace(f.Assistant.Review),
		SensitiveTerms: f.Assistant.SensitiveTerms,
	}
	if cfg.Assistant.Review != "" && cfg.Assistant.Review != "standard" && cfg.Assistant.Review != "expert" {
		return Config{}, errors.New("assistant.review must be standard or expert")
	}
	if a := cfg.Assistant; a.URL != "" || a.APIKey != "" || a.Model != "" {
		if a.URL == "" || a.APIKey == "" || a.Model == "" {
			return Config{}, errors.New("assistant requires url, api_key and model (use ${ATLAS_OPENAI_URL}, ${ATLAS_OPENAI_API_KEY} and ${ATLAS_OPENAI_MODEL})")
		}
		cfg.Assistant.Enabled = true
	}
	if cfg.Assistant.SampleSize < 1 || cfg.Assistant.Queries < 1 {
		return Config{}, errors.New("assistant.sample_size and assistant.queries must be at least 1")
	}

	if cfg.StorageURL != "" && cfg.StorageToken == "" {
		return Config{}, errors.New("storage.url requiere storage.token (usa ${ATLAS_STORAGE_TOKEN})")
	}
	if f.Crawler.MaxDepth < 0 || f.Crawler.MaxPagesPerHost < 0 || f.Crawler.Workers < 0 {
		return Config{}, errors.New("crawler: max_depth, max_pages_per_host and workers cannot be negative")
	}
	if f.Crawler.MaxAttempts < 1 || f.Crawler.DispatchBatch < 1 {
		return Config{}, errors.New("crawler: max_attempts and dispatch_batch must be at least 1")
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
		return Config{}, errors.New("crawler: revisit_interval and lease must be greater than zero")
	}
	btimeout := f.Crawler.Browser.Timeout
	if btimeout == "" {
		btimeout = "45s"
	}
	bt, err := parseDuration("crawler.browser.timeout", btimeout)
	if err != nil {
		return Config{}, err
	}
	probes := f.Crawler.Browser.Probes
	if probes == 0 {
		probes = 3
	}
	if probes < 0 {
		return Config{}, errors.New("crawler.browser.probes cannot be negative")
	}
	reviseAfter := f.Crawler.Browser.ReviseAfter
	if reviseAfter == "" {
		reviseAfter = "720h"
	}
	revise, err := parseDuration("crawler.browser.revise_after", reviseAfter)
	if err != nil {
		return Config{}, err
	}
	if revise <= 0 {
		return Config{}, errors.New("crawler.browser.revise_after must be greater than zero")
	}
	subject := f.Crawler.Browser.Subject
	if subject == "" {
		subject = "atlas.browser.render"
	}
	cfg.CrawlBrowser = CrawlBrowser{
		Enabled:     f.Crawler.Browser.Enabled,
		Subject:     subject,
		Timeout:     bt,
		Probes:      probes,
		ReviseAfter: revise,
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
		SkipQueryURLs:   f.Crawler.SkipQueryURLs,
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
		return 0, fmt.Errorf("%s must be a duration such as 1s or 500ms, not %q", field, v)
	}
	return d, nil
}

// CrawlBrowser configures the crawler's rendering with JavaScript.
type CrawlBrowser struct {
	Enabled     bool
	Subject     string        // NATS subject of the workers
	Timeout     time.Duration // maximum wait for the reply; longer than the worker's maximum time
	Probes      int           // pages compared before deciding whether a host depends on JavaScript
	ReviseAfter time.Duration // how often a host's mode is decided again
}

// AssistantConfig configures the assistant that proposes evaluation queries. The provider is chosen by
// URL: any service that speaks the OpenAI chat format (for example https://openrouter.ai/api/v1).
type AssistantConfig struct {
	Enabled    bool
	URL        string
	APIKey     string
	Model      string
	SampleSize int // documents shown to the model
	Queries    int // queries requested per language and run
	// Review is "standard" (suggest grades except for sensitive content) or "expert" (no suggestions:
	// a person grades every result).
	Review         string
	SensitiveTerms []string // added to the built-in sensitive terms
}

// refPattern recognizes ${NAME} references to environment variables. Values that only contain
// "$" (such as a bcrypt hash) are left alone.
var refPattern = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// expandNode replaces ${VAR} with the variable's value in all the scalar values of the YAML.
// An undefined variable is replaced with an empty string, so an optional secret is not an error.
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
