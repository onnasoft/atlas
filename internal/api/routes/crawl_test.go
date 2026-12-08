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

// fakeCrawl es un rastreador en memoria con la misma semántica de errores que el real.
type fakeCrawl struct {
	mu          sync.Mutex
	seeds       map[string]crawler.Seed
	resumen     []crawler.HostSummary
	intervalo   time.Duration
	propios     map[string]time.Duration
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

func appConRastreador(t *testing.T, c routes.Deps) *gin.Engine {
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

// sesionAdmin inicia sesión y devuelve la cookie autenticada y el token CSRF del panel.
func sesionAdmin(t *testing.T, r *gin.Engine) (*http.Cookie, string) {
	t.Helper()
	cookie, csrf := openLogin(t, r)
	rec := postLogin(r, cookie, csrf, testUser, testPass, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("login: status %d", rec.Code)
	}
	auth := sessionCookie(rec)
	if auth == nil {
		t.Fatal("login sin cookie")
	}
	panel := send(r, http.MethodGet, "/admin", nil, nil, auth)
	m := csrfMeta.FindStringSubmatch(panel.Body.String())
	if m == nil {
		t.Fatal("el panel no incluye el token CSRF")
	}
	return auth, m[1]
}

func enviarJSON(r *gin.Engine, method, path, body, csrf string, cookie *http.Cookie) *httptest.ResponseRecorder {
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

func TestSemillasEndpoints(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}}
	r := appConRastreador(t, routes.Deps{Crawl: fake})
	cookie, csrf := sesionAdmin(t, r)

	// Añadir sin token CSRF se rechaza.
	if rec := enviarJSON(r, http.MethodPost, "/admin/crawl/seeds", `{"url":"https://docs.example.com/"}`, "", cookie); rec.Code != http.StatusForbidden {
		t.Errorf("POST sin CSRF: %d, quería 403", rec.Code)
	}

	rec := enviarJSON(r, http.MethodPost, "/admin/crawl/seeds", `{"url":"https://docs.example.com/guia"}`, csrf, cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST: %d %s, quería 201", rec.Code, rec.Body.String())
	}
	var creada crawler.Seed
	if err := json.Unmarshal(rec.Body.Bytes(), &creada); err != nil || creada.Host != "docs.example.com" {
		t.Errorf("respuesta = %s", rec.Body.String())
	}

	if rec := enviarJSON(r, http.MethodPost, "/admin/crawl/seeds", `{"url":"https://docs.example.com/otra"}`, csrf, cookie); rec.Code != http.StatusConflict {
		t.Errorf("host repetido: %d, quería 409", rec.Code)
	}
	if rec := enviarJSON(r, http.MethodPost, "/admin/crawl/seeds", `{"url":"mailto:a@b.c"}`, csrf, cookie); rec.Code != http.StatusBadRequest {
		t.Errorf("URL inválida: %d, quería 400", rec.Code)
	}
	if rec := enviarJSON(r, http.MethodPost, "/admin/crawl/seeds", `no es json`, csrf, cookie); rec.Code != http.StatusBadRequest {
		t.Errorf("cuerpo inválido: %d, quería 400", rec.Code)
	}

	list := send(r, http.MethodGet, "/admin/crawl/seeds", nil, nil, cookie)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "docs.example.com") {
		t.Errorf("GET: %d %s", list.Code, list.Body.String())
	}

	if rec := enviarJSON(r, http.MethodDelete, "/admin/crawl/seeds/docs.example.com", "", csrf, cookie); rec.Code != http.StatusNoContent {
		t.Errorf("DELETE: %d, quería 204", rec.Code)
	}
	if rec := enviarJSON(r, http.MethodDelete, "/admin/crawl/seeds/docs.example.com", "", csrf, cookie); rec.Code != http.StatusNotFound {
		t.Errorf("DELETE de un host ausente: %d, quería 404", rec.Code)
	}
}

func TestSemillasRequierenSesion(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}}
	r := appConRastreador(t, routes.Deps{Crawl: fake})
	rec := enviarJSON(r, http.MethodPost, "/admin/crawl/seeds", `{"url":"https://docs.example.com/"}`, "", nil)
	if rec.Code == http.StatusCreated || len(fake.seeds) != 0 {
		t.Errorf("sin sesión no debe añadirse la semilla (status %d)", rec.Code)
	}
	if rec := send(r, http.MethodGet, "/admin/crawl/seeds", nil, nil, nil); rec.Code == http.StatusOK {
		t.Error("GET sin sesión no debe listar semillas")
	}
}

func TestSemillasRastreadorDesactivado(t *testing.T) {
	r := appConRastreador(t, routes.Deps{})
	cookie, csrf := sesionAdmin(t, r)
	if rec := enviarJSON(r, http.MethodPost, "/admin/crawl/seeds", `{"url":"https://docs.example.com/"}`, csrf, cookie); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("con el rastreador desactivado: %d, quería 503", rec.Code)
	}
}

// Métodos de ajustes y reindexación del fake de administración.
func (f *fakeCrawl) RevisitInterval(_ context.Context) time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.intervalo == 0 {
		return 24 * time.Hour
	}
	return f.intervalo
}

func (f *fakeCrawl) SetRevisitInterval(_ context.Context, d time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.intervalo = d
	return nil
}

func (f *fakeCrawl) SetHostRevisit(_ context.Context, host string, d time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if host == "" {
		f.intervalo = d
		return nil
	}
	if f.propios == nil {
		f.propios = map[string]time.Duration{}
	}
	if d == 0 {
		delete(f.propios, host)
	} else {
		f.propios[host] = d
	}
	return nil
}

func (f *fakeCrawl) HostRevisits(_ context.Context) (map[string]time.Duration, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]time.Duration{}
	for k, v := range f.propios {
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
