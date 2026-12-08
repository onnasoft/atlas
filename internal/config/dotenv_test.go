package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseDotEnvLine(t *testing.T) {
	casos := []struct {
		in, key, value string
		ok             bool
	}{
		{"", "", "", false},
		{"# comentario", "", "", false},
		{"ATLAS_ADDR=:9090", "ATLAS_ADDR", ":9090", true},
		{"export ATLAS_LOG_FORMAT=json", "ATLAS_LOG_FORMAT", "json", true},
		{"  ATLAS_CRAWL_DELAY = 500ms  ", "ATLAS_CRAWL_DELAY", "500ms", true},
		{"ATLAS_CRAWL_USER_AGENT=bot,ua # comentario", "ATLAS_CRAWL_USER_AGENT", "bot,ua", true},
		{`ATLAS_ADMIN_PASSWORD='pa ss#word'`, "ATLAS_ADMIN_PASSWORD", "pa ss#word", true},
		{`ATLAS_CRAWL_USER_AGENT="AtlasBot \"1\""`, "ATLAS_CRAWL_USER_AGENT", `AtlasBot "1"`, true},
		{"ATLAS_ADMIN_PASSWORD_HASH=$2a$10$abc", "ATLAS_ADMIN_PASSWORD_HASH", "$2a$10$abc", true},
		{"VACIA=", "VACIA", "", true},
	}
	for _, c := range casos {
		key, value, ok, err := parseDotEnvLine(c.in)
		if err != nil {
			t.Errorf("parseDotEnvLine(%q): error %v", c.in, err)
			continue
		}
		if ok != c.ok || key != c.key || value != c.value {
			t.Errorf("parseDotEnvLine(%q) = (%q, %q, %v); want (%q, %q, %v)", c.in, key, value, ok, c.key, c.value, c.ok)
		}
	}
	if _, _, _, err := parseDotEnvLine("SIN_IGUAL"); err == nil {
		t.Error("a line without '=' must fail")
	}
}

func TestLoadDotEnvNoSobrescribeEntorno(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("ATLAS_TEST_DOTENV_A=desde-archivo\nATLAS_TEST_DOTENV_B=desde-archivo\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ATLAS_TEST_DOTENV_A", "desde-entorno")
	t.Setenv("ATLAS_TEST_DOTENV_B", "")
	os.Unsetenv("ATLAS_TEST_DOTENV_B")
	t.Cleanup(func() { os.Unsetenv("ATLAS_TEST_DOTENV_B") })

	if err := loadDotEnv(path); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("ATLAS_TEST_DOTENV_A"); got != "desde-entorno" {
		t.Errorf("the environment should win: %q", got)
	}
	if got := os.Getenv("ATLAS_TEST_DOTENV_B"); got != "desde-archivo" {
		t.Errorf("a variable missing from the environment should come from the file: %q", got)
	}
}

func TestLoadDotEnvArchivoInexistente(t *testing.T) {
	if err := loadDotEnv(filepath.Join(t.TempDir(), "no-existe")); err != nil {
		t.Errorf("a missing .env is not an error: %v", err)
	}
}
