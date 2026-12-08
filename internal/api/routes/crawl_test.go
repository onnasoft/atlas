package routes_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/auth"
	"github.com/onnasoft/atlas/internal/crawler"
)

// fakeCrawl is an in-memory crawler with the same error semantics as the real one.
type fakeCrawl struct {
	mu          sync.Mutex
	seeds       map[string]crawler.Seed
	resumen     []crawler.HostSummary
	interval    time.Duration
	own         map[string]time.Duration
	reindexados int
}

func (f *fakeCrawl) AddSeed(_ context.Context, raw string) (crawler.Seed, error) {
	u, err := crawler.Normalize(raw)
	if err != nil {
		return crawler.Seed{}, crawler.ErrInvalidSeed
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.seeds[u.Host]; ok {
		return crawler.Seed{}, crawler.ErrSeedExists
	}
	s := crawler.Seed{Host: u.Host, URL: u.String()}
	f.seeds[u.Host] = s
	return s, nil
}

func (f *fakeCrawl) RemoveSeed(_ context.Context, host string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.seeds[host]; !ok {
		return crawler.ErrSeedNotFound
	}
	delete(f.seeds, host)
	return nil
}

func (f *fakeCrawl) Progress(_ context.Context) ([]crawler.HostSummary, error) {
	return f.resumen, nil
}

func (f *fakeCrawl) ListSeeds(_ context.Context) ([]crawler.Seed, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []crawler.Seed
	for _, s := range f.seeds {
		out = append(out, s)
	}
	return out, nil
}

func appWithCrawler(t *testing.T, c routes.Deps) *gin.Engine {
	t.Helper()
	hash, err := auth.HashPassword(testPass)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := auth.NewService(auth.Credentials{Username: testUser, PasswordHash: hash})
	if err != nil {
		t.Fatal(err)
	}
	c.Auth = svc
	r := gin.New()
	routes.Register(r, c)
	return r
}

// adminSession signs in and returns the authenticated cookie and the panel's CSRF token.
func adminSession(t *testing.T, r *gin.Engine) (*http.Cookie, string) {
	t.Helper()
	cookie, csrf := openLogin(t, r)
	rec := postLogin(r, cookie, csrf, testUser, testPass, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("login: status %d", rec.Code)
	}
	auth := sessionCookie(rec)
	if auth == nil {
		t.Fatal("login did not return a cookie")
	}
	panel := send(r, http.MethodGet, "/admin", nil, nil, auth)
	m := csrfMeta.FindStringSubmatch(panel.Body.String())
	if m == nil {
		t.Fatal("the panel does not include the CSRF token")
	}
	return auth, m[1]
}

func sendJSON(r *gin.Engine, method, path, body, csrf string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if csrf != "" {
		req.Header.Set("X-CSRF-Token", csrf)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestSeedsEndpoints(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}}
	r := appWithCrawler(t, routes.Deps{Crawl: fake})
	cookie, csrf := adminSession(t, r)

	// Adding without a CSRF token is rejected.
	if rec := sendJSON(r, http.MethodPost, "/admin/crawl/seeds", `{"url":"https://docs.example.com/"}`, "", cookie); rec.Code != http.StatusForbidden {
		t.Errorf("POST without CSRF: %d, want 403", rec.Code)
	}

	rec := sendJSON(r, http.MethodPost, "/admin/crawl/seeds", `{"url":"https://docs.example.com/guide"}`, csrf, cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST: %d %s, want 201", rec.Code, rec.Body.String())
	}
	var created crawler.Seed
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.Host != "docs.example.com" {
		t.Errorf("respuesta = %s", rec.Body.String())
	}

	if rec := sendJSON(r, http.MethodPost, "/admin/crawl/seeds", `{"url":"https://docs.example.com/other"}`, csrf, cookie); rec.Code != http.StatusConflict {
		t.Errorf("host repetido: %d, want 409", rec.Code)
	}
	if rec := sendJSON(r, http.MethodPost, "/admin/crawl/seeds", `{"url":"mailto:a@b.c"}`, csrf, cookie); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid URL: %d, want 400", rec.Code)
	}
	if rec := sendJSON(r, http.MethodPost, "/admin/crawl/seeds", `not json`, csrf, cookie); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid body: %d, want 400", rec.Code)
	}

	list := send(r, http.MethodGet, "/admin/crawl/seeds", nil, nil, cookie)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "docs.example.com") {
		t.Errorf("GET: %d %s", list.Code, list.Body.String())
	}

	if rec := sendJSON(r, http.MethodDelete, "/admin/crawl/seeds/docs.example.com", "", csrf, cookie); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE: %d, want 204", rec.Code)
	}
	if rec := sendJSON(r, http.MethodDelete, "/admin/crawl/seeds/docs.example.com", "", csrf, cookie); rec.Code != http.StatusNotFound {
		t.Errorf("DELETE de un host ausente: %d, want 404", rec.Code)
	}
}

func TestSeedsRequireSession(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}}
	r := appWithCrawler(t, routes.Deps{Crawl: fake})
	rec := sendJSON(r, http.MethodPost, "/admin/crawl/seeds", `{"url":"https://docs.example.com/"}`, "", nil)
	if rec.Code == http.StatusCreated || len(fake.seeds) != 0 {
		t.Errorf("without a session the seed must not be added (status %d)", rec.Code)
	}
	if rec := send(r, http.MethodGet, "/admin/crawl/seeds", nil, nil, nil); rec.Code == http.StatusOK {
		t.Error("GET without a session must not list seeds")
	}
}

func TestSeedsCrawlerDisabled(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{})
	cookie, csrf := adminSession(t, r)
	if rec := sendJSON(r, http.MethodPost, "/admin/crawl/seeds", `{"url":"https://docs.example.com/"}`, csrf, cookie); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("with the crawler disabled: %d, want 503", rec.Code)
	}
}

// Settings and reindex methods of the admin fake.
func (f *fakeCrawl) RevisitInterval(_ context.Context) time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.interval == 0 {
		return 24 * time.Hour
	}
	return f.interval
}

func (f *fakeCrawl) SetRevisitInterval(_ context.Context, d time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.interval = d
	return nil
}

func (f *fakeCrawl) SetHostRevisit(_ context.Context, host string, d time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if host == "" {
		f.interval = d
		return nil
	}
	if f.own == nil {
		f.own = map[string]time.Duration{}
	}
	if d == 0 {
		delete(f.own, host)
	} else {
		f.own[host] = d
	}
	return nil
}

func (f *fakeCrawl) HostRevisits(_ context.Context) (map[string]time.Duration, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]time.Duration{}
	for k, v := range f.own {
		out[k] = v
	}
	return out, nil
}

func (f *fakeCrawl) ReindexAll(_ context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reindexados++
	return 766, nil
}
