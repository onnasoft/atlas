package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/onnasoft/atlas/internal/auth"
)

func TestDecodeSinArchivoUsaDefectos(t *testing.T) {
	cfg, err := decode(nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":8080" || cfg.LogFormat != "text" || cfg.NATSURL != "nats://127.0.0.1:4222" {
		t.Errorf("defectos del servidor: %+v", cfg)
	}
	if cfg.Crawl.Workers != 4 || cfg.Crawl.MaxDepth != 3 || cfg.Crawl.DelayPerHost != time.Second {
		t.Errorf("defectos del rastreador: %+v", cfg.Crawl)
	}
	if cfg.CrawlEnabled || cfg.StorageURL != "" {
		t.Error("el rastreador y el almacenamiento deben estar desactivados por defecto")
	}
}

func TestDecodeYAML(t *testing.T) {
	cfg, err := decode([]byte(`
server:
  addr: ":9090"
  cookie_secure: true
admin:
  username: admin@example.com
nats:
  url: nats://nats.internal:4222
crawler:
  enabled: true
  max_depth: 5
  delay: 500ms
  workers: 8
database:
  url: postgres://atlas@db.internal/atlas
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Addr != ":9090" || !cfg.CookieSecure || cfg.Admin.Username != "admin@example.com" {
		t.Errorf("servidor/admin: %+v", cfg)
	}
	if cfg.NATSURL != "nats://nats.internal:4222" || !cfg.CrawlEnabled {
		t.Errorf("nats/crawler: %+v", cfg)
	}
	if cfg.Crawl.MaxDepth != 5 || cfg.Crawl.Workers != 8 || cfg.Crawl.DelayPerHost != 500*time.Millisecond {
		t.Errorf("crawl: %+v", cfg.Crawl)
	}
	// Las claves omitidas conservan su valor por defecto.
	if cfg.Crawl.MaxPagesPerHost != 1000 {
		t.Errorf("max_pages_per_host = %d, quiero 1000", cfg.Crawl.MaxPagesPerHost)
	}
}

func TestDecodeExpandeReferenciasDeEntorno(t *testing.T) {
	t.Setenv("ATLAS_TEST_TOKEN", "secreto-123")
	hash, err := auth.HashPassword("clave")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ATLAS_TEST_HASH", hash)

	cfg, err := decode([]byte(`
storage:
  url: https://atlas-storage.example.workers.dev
  token: ${ATLAS_TEST_TOKEN}
embeddings:
  base_url: http://127.0.0.1:8081/v1
  api_key: ${ATLAS_TEST_TOKEN}
  model: bge-base-en-v1.5
  dimensions: 768
admin:
  password_hash: ${ATLAS_TEST_HASH}
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.StorageToken != "secreto-123" {
		t.Errorf("token = %q", cfg.StorageToken)
	}
	if cfg.Admin.PasswordHash != hash {
		t.Error("el hash debe llegar intacto")
	}
}

func TestDecodeHashLiteralConSignoDolar(t *testing.T) {
	// Un hash escrito directamente en el YAML contiene "$" pero no ${...}: debe conservarse.
	hash, _ := auth.HashPassword("clave")
	cfg, err := decode([]byte("admin:\n  password_hash: '" + hash + "'\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Admin.PasswordHash != hash {
		t.Errorf("hash alterado: %q", cfg.Admin.PasswordHash)
	}
}

func TestDecodePasswordEnClaroSeHashea(t *testing.T) {
	cfg, err := decode([]byte("admin:\n  password: clave-de-prueba\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !auth.VerifyPassword(cfg.Admin.PasswordHash, "clave-de-prueba") {
		t.Error("admin.password debe quedar hasheado")
	}
}

func TestDecodeValidaciones(t *testing.T) {
	casos := map[string]string{
		"storage sin token":          "storage:\n  url: https://x.workers.dev\n",
		"storage sin embeddings":     "storage:\n  url: https://x.workers.dev\n  token: t\n",
		"embeddings sin modelo":      "embeddings:\n  base_url: http://x/v1\n  api_key: k\n  dimensions: 768\n",
		"embeddings sin dimensiones": "embeddings:\n  base_url: http://x/v1\n  api_key: k\n  model: m\n",
		"embeddings sin clave":       "embeddings:\n  base_url: http://x/v1\n  model: m\n  dimensions: 768\n",
		"delay inválido":             "crawler:\n  delay: rapido\n",
		"workers negativos":          "crawler:\n  workers: -1\n",
		"yaml mal formado":           "server: [sin cerrar\n",
	}
	for nombre, yml := range casos {
		if _, err := decode([]byte(yml)); err == nil {
			t.Errorf("%s: debía fallar", nombre)
		}
	}
}

func TestLoadArchivoExplicitoInexistenteFalla(t *testing.T) {
	t.Setenv("ATLAS_ENV_FILE", filepath.Join(t.TempDir(), "no-env"))
	t.Setenv("ATLAS_CONFIG", filepath.Join(t.TempDir(), "no-existe.yaml"))
	if _, err := Load(); err == nil {
		t.Error("una ruta de ATLAS_CONFIG inexistente debe fallar")
	}
}

func TestLoadLeeArchivoYVariablesDeDotEnv(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	yamlPath := filepath.Join(dir, "atlas.yaml")
	if err := os.WriteFile(envPath, []byte("ATLAS_TEST_LOAD_TOKEN=desde-dotenv\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(yamlPath, []byte("storage:\n  url: https://s.example\n  token: ${ATLAS_TEST_LOAD_TOKEN}\nembeddings:\n  base_url: http://127.0.0.1:8081/v1\n  api_key: ${ATLAS_TEST_LOAD_TOKEN}\n  model: bge-base-en-v1.5\n  dimensions: 768\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ATLAS_ENV_FILE", envPath)
	t.Setenv("ATLAS_CONFIG", yamlPath)
	os.Unsetenv("ATLAS_TEST_LOAD_TOKEN")
	t.Cleanup(func() { os.Unsetenv("ATLAS_TEST_LOAD_TOKEN") })

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.StorageToken != "desde-dotenv" || !strings.HasPrefix(cfg.StorageURL, "https://") {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestDecodeRastreadorRequiereBaseDeDatos(t *testing.T) {
	if _, err := decode([]byte("crawler:\n  enabled: true\n")); err == nil {
		t.Error("crawler.enabled sin database.url debe fallar")
	}
	cfg, err := decode([]byte("crawler:\n  enabled: true\ndatabase:\n  url: postgres://x@h/db\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DatabaseURL != "postgres://x@h/db" || cfg.Crawl.Lease != 5*time.Minute || cfg.Crawl.MaxAttempts != 5 {
		t.Errorf("cfg = %+v / %+v", cfg, cfg.Crawl)
	}
}
