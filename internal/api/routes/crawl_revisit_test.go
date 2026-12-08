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

// sendForm sends a form with the CSRF token and the session, the way the panel does.
func sendForm(r *gin.Engine, path string, campos url.Values, csrf string, cookie *http.Cookie) *httptest.ResponseRecorder {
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

func TestRevisitSavesOnlyPanelIntervals(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}}
	r := appWithCrawler(t, routes.Deps{Crawl: fake})
	cookie, csrf := adminSession(t, r)

	rec := sendForm(r, "/admin/crawlers/revisit", url.Values{"interval": {"168h"}}, csrf, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Revisit interval saved") {
		t.Fatalf("valid interval: %d %s", rec.Code, rec.Body.String())
	}
	if fake.interval != 7*24*time.Hour {
		t.Errorf("interval guardado = %v; want 168h", fake.interval)
	}

	rec = sendForm(r, "/admin/crawlers/revisit", url.Values{"interval": {"0s"}}, csrf, cookie)
	if !strings.Contains(rec.Body.String(), "Choose one of the listed intervals") {
		t.Errorf("an interval outside the list must be rejected: %s", rec.Body.String())
	}
	if fake.interval != 7*24*time.Hour {
		t.Errorf("a rejected interval must not change the saved one: %v", fake.interval)
	}
}

func TestReindexarYaProgramaLasPaginas(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}}
	r := appWithCrawler(t, routes.Deps{Crawl: fake})
	cookie, csrf := adminSession(t, r)

	rec := sendForm(r, "/admin/crawlers/reindex", url.Values{}, csrf, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "766 page(s) scheduled") {
		t.Fatalf("reindex now: %d %s", rec.Code, rec.Body.String())
	}
	if fake.reindexados != 1 {
		t.Errorf("ReindexAll llamado %d veces; want 1", fake.reindexados)
	}
}

func TestRevisitRequiresCSRF(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}}
	r := appWithCrawler(t, routes.Deps{Crawl: fake})
	cookie, _ := adminSession(t, r)

	req := httptest.NewRequest(http.MethodPost, "/admin/crawlers/reindex", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("reindex without CSRF: %d, want 403", rec.Code)
	}
	if fake.reindexados != 0 {
		t.Error("without CSRF it must not be reindexed")
	}
}

func TestRevisitPerDomainSavesAndRestores(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{"example.test": {Host: "example.test", URL: "https://example.test/"}}}
	r := appWithCrawler(t, routes.Deps{Crawl: fake})
	cookie, csrf := adminSession(t, r)

	rec := sendForm(r, "/admin/crawlers/revisit", url.Values{"host": {"example.test"}, "interval": {"6h"}}, csrf, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "saved for example.test") {
		t.Fatalf("per-domain interval: %d %s", rec.Code, rec.Body.String())
	}
	if fake.own["example.test"] != 6*time.Hour {
		t.Errorf("interval own = %v; want 6h", fake.own["example.test"])
	}

	rec = sendForm(r, "/admin/crawlers/revisit", url.Values{"host": {"example.test"}, "interval": {"default"}}, csrf, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("restaurar: %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := fake.own["example.test"]; ok {
		t.Error("'default' must remove the domain's own interval")
	}
}

func TestRevisitPerDomainRejectsUnknownDomains(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}}
	r := appWithCrawler(t, routes.Deps{Crawl: fake})
	cookie, csrf := adminSession(t, r)

	rec := sendForm(r, "/admin/crawlers/revisit", url.Values{"host": {"no-existe.test"}, "interval": {"6h"}}, csrf, cookie)
	if !strings.Contains(rec.Body.String(), "not being crawled") {
		t.Errorf("a domain that is not crawled must be rejected: %s", rec.Body.String())
	}
	if len(fake.own) != 0 {
		t.Errorf("nothing must be saved for an unknown domain: %v", fake.own)
	}

	rec = sendForm(r, "/admin/crawlers/revisit", url.Values{"interval": {"default"}}, csrf, cookie)
	if !strings.Contains(rec.Body.String(), "Choose one of the listed intervals") {
		t.Errorf("'default' without a domain is not a valid global interval: %s", rec.Body.String())
	}
}
