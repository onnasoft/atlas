package routes_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/crawler"
)

// allowLoopback replaces the public host check: the tests use a local server.
func allowLoopback(context.Context, string) error { return nil }

// robotsServer serves a test robots.txt and returns its host:port.
func robotsServer(t *testing.T, status int, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Host
}

func TestIndexingRequiereSesion(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{Crawl: &fakeCrawl{seeds: map[string]crawler.Seed{}}})
	rec := send(r, http.MethodGet, "/admin/indexing", nil, nil, nil)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "/login") {
		t.Errorf("no session: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestIndexingPaginaConRastreadorActivo(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{Crawl: &fakeCrawl{seeds: map[string]crawler.Seed{}}})
	cookie, _ := adminSession(t, r)
	rec := send(r, http.MethodGet, "/admin/indexing", nil, nil, cookie)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `hx-post="/admin/indexing/robots"`) ||
		!strings.Contains(body, `hx-get="/admin/indexing/progress"`) {
		t.Errorf("status %d; the page must have the form and the progress", rec.Code)
	}
}

func TestIndexingPaginaSinRastreadorAvisa(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{})
	cookie, _ := adminSession(t, r)
	rec := send(r, http.MethodGet, "/admin/indexing", nil, nil, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "crawler.enabled") {
		t.Errorf("disabled crawler must warn: status %d", rec.Code)
	}
}

func TestIndexingRobotsResumeYOfreceIniciar(t *testing.T) {
	host := robotsServer(t, http.StatusOK, "User-agent: *\nDisallow: /privado\n")
	r := appWithCrawler(t, routes.Deps{
		Crawl:     &fakeCrawl{seeds: map[string]crawler.Seed{}},
		Fetcher:   crawler.NewFetcher("AtlasBot/test"),
		UserAgent: "AtlasBot/test",
		HostCheck: allowLoopback,
	})
	cookie, csrf := adminSession(t, r)

	rec := send(r, http.MethodPost, "/admin/indexing/robots", url.Values{"domain": {"http://" + host}}, map[string]string{"X-CSRF-Token": csrf}, cookie)
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, body)
	}
	if !strings.Contains(body, "robots.txt restricts some paths") {
		t.Errorf("the verdict is missing: %s", body)
	}
	if !strings.Contains(body, `value="http://`+host+`/"`) || !strings.Contains(body, "Start indexing") {
		t.Errorf("must offer starting with the site root: %s", body)
	}
}

func TestIndexingRobotsRechazaHostsPrivados(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{
		Crawl:   &fakeCrawl{seeds: map[string]crawler.Seed{}},
		Fetcher: crawler.NewFetcher("AtlasBot/test"),
	})
	cookie, csrf := adminSession(t, r)
	for _, domain := range []string{"localhost", "127.0.0.1", "10.0.0.1"} {
		rec := send(r, http.MethodPost, "/admin/indexing/robots", url.Values{"domain": {domain}}, map[string]string{"X-CSRF-Token": csrf}, cookie)
		if !strings.Contains(rec.Body.String(), "Only public domains") {
			t.Errorf("%s must be rejected: %s", domain, rec.Body.String())
		}
	}
}

func TestIndexingDominioInvalido(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{Crawl: &fakeCrawl{seeds: map[string]crawler.Seed{}}, Fetcher: crawler.NewFetcher("x")})
	cookie, csrf := adminSession(t, r)
	rec := send(r, http.MethodPost, "/admin/indexing/robots", url.Values{"domain": {"   "}}, map[string]string{"X-CSRF-Token": csrf}, cookie)
	if !strings.Contains(rec.Body.String(), "Enter a valid domain") {
		t.Errorf("empty domain: %s", rec.Body.String())
	}
}

func TestIndexingIniciaYNoDuplica(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}}
	r := appWithCrawler(t, routes.Deps{Crawl: fake, HostCheck: allowLoopback})
	cookie, csrf := adminSession(t, r)
	headers := map[string]string{"X-CSRF-Token": csrf}

	rec := send(r, http.MethodPost, "/admin/indexing/start", url.Values{"domain": {"https://example.org/"}}, headers, cookie)
	if !strings.Contains(rec.Body.String(), "Indexing started for example.org.") {
		t.Errorf("primera vez: %s", rec.Body.String())
	}
	if _, ok := fake.seeds["example.org"]; !ok {
		t.Error("the domain must become a seed")
	}
	rec = send(r, http.MethodPost, "/admin/indexing/start", url.Values{"domain": {"https://example.org/"}}, headers, cookie)
	if !strings.Contains(rec.Body.String(), "already being indexed") {
		t.Errorf("segunda vez: %s", rec.Body.String())
	}
}

func TestIndexingProgresoMuestraCadaDominio(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}, resumen: []crawler.HostSummary{{
		Host:         "example.org",
		States:       map[string]int{"done": 3, "pending": 2, "failed": 1},
		Documents:    4,
		LastActivity: time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC),
	}}}
	r := appWithCrawler(t, routes.Deps{Crawl: fake})
	cookie, _ := adminSession(t, r)

	rec := send(r, http.MethodGet, "/admin/indexing/progress", nil, nil, cookie)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "example.org") || !strings.Contains(body, "2026-12-07 10:30:00") {
		t.Errorf("progreso: status %d: %s", rec.Code, body)
	}
	if !strings.Contains(body, ">4<") {
		t.Errorf("must show the 4 documents: %s", body)
	}

	fake.resumen = nil
	rec = send(r, http.MethodGet, "/admin/indexing/progress", nil, nil, cookie)
	if !strings.Contains(rec.Body.String(), "No domains yet") {
		t.Errorf("no domains: %s", rec.Body.String())
	}
}
