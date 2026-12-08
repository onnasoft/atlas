package routes_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/crawler"
)

func TestCrawlersRequiereSesion(t *testing.T) {
	r := appConRastreador(t, routes.Deps{Crawl: &fakeCrawl{seeds: map[string]crawler.Seed{}}})
	rec := send(r, http.MethodGet, "/admin/crawlers", nil, nil, nil)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "/login") {
		t.Errorf("sin sesión: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestCrawlersPaginaYLista(t *testing.T) {
	fake := &fakeCrawl{
		seeds: map[string]crawler.Seed{"ejemplo.org": {Host: "ejemplo.org", URL: "https://ejemplo.org/", AddedAt: time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)}},
		resumen: []crawler.HostSummary{{
			Host: "ejemplo.org", States: map[string]int{"done": 4, "pending": 2, "failed": 1}, Documents: 4,
			LastActivity: time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC),
		}},
	}
	r := appConRastreador(t, routes.Deps{Crawl: fake})
	cookie, _ := sesionAdmin(t, r)

	page := send(r, http.MethodGet, "/admin/crawlers", nil, nil, cookie)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `hx-get="/admin/crawlers/list"`) {
		t.Fatalf("página: status %d", page.Code)
	}

	rec := send(r, http.MethodGet, "/admin/crawlers/list", nil, nil, cookie)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "ejemplo.org") || !strings.Contains(body, "2026-12-07 10:30:00") ||
		!strings.Contains(body, ">4<") || !strings.Contains(body, `value="ejemplo.org"`) {
		t.Errorf("lista: status %d: %s", rec.Code, body)
	}
}

func TestCrawlersListaVaciaYSinRastreador(t *testing.T) {
	r := appConRastreador(t, routes.Deps{Crawl: &fakeCrawl{seeds: map[string]crawler.Seed{}}})
	cookie, _ := sesionAdmin(t, r)
	rec := send(r, http.MethodGet, "/admin/crawlers/list", nil, nil, cookie)
	if !strings.Contains(rec.Body.String(), "No domains are being crawled") {
		t.Errorf("lista vacía: %s", rec.Body.String())
	}

	r2 := appConRastreador(t, routes.Deps{})
	cookie2, _ := sesionAdmin(t, r2)
	page := send(r2, http.MethodGet, "/admin/crawlers", nil, nil, cookie2)
	if !strings.Contains(page.Body.String(), "crawler.enabled") {
		t.Errorf("sin rastreador debe avisar: %s", page.Body.String())
	}
}

func TestCrawlersDetieneUnDominio(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{"ejemplo.org": {Host: "ejemplo.org"}}}
	r := appConRastreador(t, routes.Deps{Crawl: fake})
	cookie, csrf := sesionAdmin(t, r)
	headers := map[string]string{"X-CSRF-Token": csrf}

	rec := send(r, http.MethodPost, "/admin/crawlers/stop", url.Values{"host": {"ejemplo.org"}}, headers, cookie)
	if !strings.Contains(rec.Body.String(), "Stopped crawling ejemplo.org.") {
		t.Errorf("detener: %s", rec.Body.String())
	}
	if _, ok := fake.seeds["ejemplo.org"]; ok {
		t.Error("el dominio debe salir de las semillas")
	}

	rec = send(r, http.MethodPost, "/admin/crawlers/stop", url.Values{"host": {"ejemplo.org"}}, headers, cookie)
	if !strings.Contains(rec.Body.String(), "not being crawled") {
		t.Errorf("segunda vez: %s", rec.Body.String())
	}
	rec = send(r, http.MethodPost, "/admin/crawlers/stop", url.Values{"host": {"  "}}, headers, cookie)
	if !strings.Contains(rec.Body.String(), "Choose a domain") {
		t.Errorf("host vacío: %s", rec.Body.String())
	}
}
