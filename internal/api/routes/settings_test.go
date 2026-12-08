package routes_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/config"
)

func TestSettingsRequiereSesionYMuestraConfiguracionSinSecretos(t *testing.T) {
	cfg := config.Config{
		Addr:         ":8080",
		StorageURL:   "https://storage.example.test",
		StorageToken: "token-secreto-123",
		DatabaseURL:  "postgres://usuario:clave-secreta@db/atlas",
	}
	cfg.Crawl.UserAgent = "AtlasBot/0.1 (+https://example.test)"
	cfg.Crawl.Workers = 4
	cfg.Crawl.SkipQueryURLs = true
	r := appConRastreador(t, routes.Deps{Settings: cfg.Sections()})

	sin := send(r, http.MethodGet, "/admin/settings", nil, nil, nil)
	if sin.Code != http.StatusSeeOther || !strings.Contains(sin.Header().Get("Location"), "/login") {
		t.Fatalf("sin sesión: status %d", sin.Code)
	}

	cookie, _ := sesionAdmin(t, r)
	rec := send(r, http.MethodGet, "/admin/settings", nil, nil, cookie)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "https://storage.example.test") || !strings.Contains(body, "Skip URLs with query strings") {
		t.Fatalf("ajustes: status %d, body %s", rec.Code, body)
	}
	if strings.Contains(body, "token-secreto-123") || strings.Contains(body, "clave-secreta") {
		t.Error("la página de ajustes no debe mostrar secretos")
	}
	if !strings.Contains(body, "configured") {
		t.Error("los secretos definidos deben indicarse como configurados")
	}
}
