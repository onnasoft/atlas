package routes_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/crawler"
)

// enviarForm manda un formulario con el token CSRF y la sesión, como lo hace el panel.
func enviarForm(r *gin.Engine, path string, campos url.Values, csrf string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(campos.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-CSRF-Token", csrf)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestRevisitaGuardaSoloIntervalosDelPanel(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}}
	r := appConRastreador(t, routes.Deps{Crawl: fake})
	cookie, csrf := sesionAdmin(t, r)

	rec := enviarForm(r, "/admin/crawlers/revisit", url.Values{"interval": {"168h"}}, csrf, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Revisit interval saved") {
		t.Fatalf("intervalo válido: %d %s", rec.Code, rec.Body.String())
	}
	if fake.intervalo != 7*24*time.Hour {
		t.Errorf("intervalo guardado = %v; quiero 168h", fake.intervalo)
	}

	rec = enviarForm(r, "/admin/crawlers/revisit", url.Values{"interval": {"0s"}}, csrf, cookie)
	if !strings.Contains(rec.Body.String(), "Choose one of the listed intervals") {
		t.Errorf("un intervalo fuera de la lista debe rechazarse: %s", rec.Body.String())
	}
	if fake.intervalo != 7*24*time.Hour {
		t.Errorf("un intervalo rechazado no debe cambiar el guardado: %v", fake.intervalo)
	}
}

func TestReindexarYaProgramaLasPaginas(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}}
	r := appConRastreador(t, routes.Deps{Crawl: fake})
	cookie, csrf := sesionAdmin(t, r)

	rec := enviarForm(r, "/admin/crawlers/reindex", url.Values{}, csrf, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "766 page(s) scheduled") {
		t.Fatalf("reindexar ya: %d %s", rec.Code, rec.Body.String())
	}
	if fake.reindexados != 1 {
		t.Errorf("ReindexAll llamado %d veces; quiero 1", fake.reindexados)
	}
}

func TestRevisitaRequiereCSRF(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}}
	r := appConRastreador(t, routes.Deps{Crawl: fake})
	cookie, _ := sesionAdmin(t, r)

	req := httptest.NewRequest(http.MethodPost, "/admin/crawlers/reindex", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("reindexar sin CSRF: %d, quería 403", rec.Code)
	}
	if fake.reindexados != 0 {
		t.Error("sin CSRF no debe reindexarse")
	}
}

func TestRevisitaPorDominioGuardaYRestaura(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{"ejemplo.test": {Host: "ejemplo.test", URL: "https://ejemplo.test/"}}}
	r := appConRastreador(t, routes.Deps{Crawl: fake})
	cookie, csrf := sesionAdmin(t, r)

	rec := enviarForm(r, "/admin/crawlers/revisit", url.Values{"host": {"ejemplo.test"}, "interval": {"6h"}}, csrf, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "saved for ejemplo.test") {
		t.Fatalf("intervalo por dominio: %d %s", rec.Code, rec.Body.String())
	}
	if fake.propios["ejemplo.test"] != 6*time.Hour {
		t.Errorf("intervalo propio = %v; quiero 6h", fake.propios["ejemplo.test"])
	}

	rec = enviarForm(r, "/admin/crawlers/revisit", url.Values{"host": {"ejemplo.test"}, "interval": {"default"}}, csrf, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("restaurar: %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := fake.propios["ejemplo.test"]; ok {
		t.Error("'default' debe quitar el intervalo propio del dominio")
	}
}

func TestRevisitaPorDominioRechazaDominiosDesconocidos(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}}
	r := appConRastreador(t, routes.Deps{Crawl: fake})
	cookie, csrf := sesionAdmin(t, r)

	rec := enviarForm(r, "/admin/crawlers/revisit", url.Values{"host": {"no-existe.test"}, "interval": {"6h"}}, csrf, cookie)
	if !strings.Contains(rec.Body.String(), "not being crawled") {
		t.Errorf("un dominio que no se rastrea debe rechazarse: %s", rec.Body.String())
	}
	if len(fake.propios) != 0 {
		t.Errorf("no debe guardarse nada para un dominio desconocido: %v", fake.propios)
	}

	rec = enviarForm(r, "/admin/crawlers/revisit", url.Values{"interval": {"default"}}, csrf, cookie)
	if !strings.Contains(rec.Body.String(), "Choose one of the listed intervals") {
		t.Errorf("'default' sin dominio no es un intervalo global válido: %s", rec.Body.String())
	}
}
