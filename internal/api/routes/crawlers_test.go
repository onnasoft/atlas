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
	r := appWithCrawler(t, routes.Deps{Crawl: &fakeCrawl{seeds: map[string]crawler.Seed{}}})
	rec := send(r, http.MethodGet, "/admin/crawlers", nil, nil, nil)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "/login") {
		t.Errorf("no session: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestCrawlersPaginaYLista(t *testing.T) {
	fake := &fakeCrawl{
		seeds: map[string]crawler.Seed{"example.org": {Host: "example.org", URL: "https://example.org/", AddedAt: time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)}},
		resumen: []crawler.HostSummary{{
			Host: "example.org", States: map[string]int{"done": 4, "pending": 2, "failed": 1}, Documents: 4,
			LastActivity: time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC),
		}},
	}
	r := appWithCrawler(t, routes.Deps{Crawl: fake})
	cookie, _ := adminSession(t, r)

	page := send(r, http.MethodGet, "/admin/crawlers", nil, nil, cookie)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `hx-get="/admin/crawlers/list"`) {
		t.Fatalf("page: status %d", page.Code)
	}

	rec := send(r, http.MethodGet, "/admin/crawlers/list", nil, nil, cookie)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "example.org") || !strings.Contains(body, "2026-12-07 10:30:00") ||
		!strings.Contains(body, ">4<") || !strings.Contains(body, `value="example.org"`) {
		t.Errorf("list: status %d: %s", rec.Code, body)
	}
}

func TestCrawlersListaVaciaYSinRastreador(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{Crawl: &fakeCrawl{seeds: map[string]crawler.Seed{}}})
	cookie, _ := adminSession(t, r)
	rec := send(r, http.MethodGet, "/admin/crawlers/list", nil, nil, cookie)
	if !strings.Contains(rec.Body.String(), "No domains are being crawled") {
		t.Errorf("empty list: %s", rec.Body.String())
	}

	r2 := appWithCrawler(t, routes.Deps{})
	cookie2, _ := adminSession(t, r2)
	page := send(r2, http.MethodGet, "/admin/crawlers", nil, nil, cookie2)
	if !strings.Contains(page.Body.String(), "crawler.enabled") {
		t.Errorf("disabled crawler must warn: %s", page.Body.String())
	}
}

func TestCrawlersDetieneUnDominio(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{"example.org": {Host: "example.org"}}}
	r := appWithCrawler(t, routes.Deps{Crawl: fake})
	cookie, csrf := adminSession(t, r)
	headers := map[string]string{"X-CSRF-Token": csrf}

	rec := send(r, http.MethodPost, "/admin/crawlers/stop", url.Values{"host": {"example.org"}}, headers, cookie)
	if !strings.Contains(rec.Body.String(), "Stopped crawling example.org.") {
		t.Errorf("detener: %s", rec.Body.String())
	}
	if _, ok := fake.seeds["example.org"]; ok {
		t.Error("the domain must be removed from the seeds")
	}

	rec = send(r, http.MethodPost, "/admin/crawlers/stop", url.Values{"host": {"example.org"}}, headers, cookie)
	if !strings.Contains(rec.Body.String(), "not being crawled") {
		t.Errorf("segunda vez: %s", rec.Body.String())
	}
	rec = send(r, http.MethodPost, "/admin/crawlers/stop", url.Values{"host": {"  "}}, headers, cookie)
	if !strings.Contains(rec.Body.String(), "Choose a domain") {
		t.Errorf("empty host: %s", rec.Body.String())
	}
}
