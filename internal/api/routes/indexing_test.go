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

// permitirLoopback reemplaza la comprobación de hosts públicos: las pruebas usan un servidor local.
func permitirLoopback(context.Context, string) error { return nil }

// servidorRobots sirve un robots.txt de prueba y devuelve su host:puerto.
func servidorRobots(t *testing.T, status int, body string) string {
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
	r := appConRastreador(t, routes.Deps{Crawl: &fakeCrawl{seeds: map[string]crawler.Seed{}}})
	rec := send(r, http.MethodGet, "/admin/indexing", nil, nil, nil)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "/login") {
		t.Errorf("sin sesión: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestIndexingPaginaConRastreadorActivo(t *testing.T) {
	r := appConRastreador(t, routes.Deps{Crawl: &fakeCrawl{seeds: map[string]crawler.Seed{}}})
	cookie, _ := sesionAdmin(t, r)
	rec := send(r, http.MethodGet, "/admin/indexing", nil, nil, cookie)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `hx-post="/admin/indexing/robots"`) ||
		!strings.Contains(body, `hx-get="/admin/indexing/progress"`) {
		t.Errorf("status %d; la página debe tener el formulario y el progreso", rec.Code)
	}
}

func TestIndexingPaginaSinRastreadorAvisa(t *testing.T) {
	r := appConRastreador(t, routes.Deps{})
	cookie, _ := sesionAdmin(t, r)
	rec := send(r, http.MethodGet, "/admin/indexing", nil, nil, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "crawler.enabled") {
		t.Errorf("sin rastreador debe avisar: status %d", rec.Code)
	}
}

func TestIndexingRobotsResumeYOfreceIniciar(t *testing.T) {
	host := servidorRobots(t, http.StatusOK, "User-agent: *\nDisallow: /privado\n")
	r := appConRastreador(t, routes.Deps{
		Crawl:     &fakeCrawl{seeds: map[string]crawler.Seed{}},
		Fetcher:   crawler.NewFetcher("AtlasBot/test"),
		UserAgent: "AtlasBot/test",
		HostCheck: permitirLoopback,
	})
	cookie, csrf := sesionAdmin(t, r)

	rec := send(r, http.MethodPost, "/admin/indexing/robots", url.Values{"domain": {"http://" + host}}, map[string]string{"X-CSRF-Token": csrf}, cookie)
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, body)
	}
	if !strings.Contains(body, "robots.txt restricts some paths") {
		t.Errorf("falta el veredicto: %s", body)
	}
	if !strings.Contains(body, `value="http://`+host+`/"`) || !strings.Contains(body, "Start indexing") {
		t.Errorf("debe ofrecer iniciar con la raíz del sitio: %s", body)
	}
}

func TestIndexingRobotsRechazaHostsPrivados(t *testing.T) {
	r := appConRastreador(t, routes.Deps{
		Crawl:   &fakeCrawl{seeds: map[string]crawler.Seed{}},
		Fetcher: crawler.NewFetcher("AtlasBot/test"),
	})
	cookie, csrf := sesionAdmin(t, r)
	for _, dominio := range []string{"localhost", "127.0.0.1", "10.0.0.1"} {
		rec := send(r, http.MethodPost, "/admin/indexing/robots", url.Values{"domain": {dominio}}, map[string]string{"X-CSRF-Token": csrf}, cookie)
		if !strings.Contains(rec.Body.String(), "Only public domains") {
			t.Errorf("%s debe rechazarse: %s", dominio, rec.Body.String())
		}
	}
}

func TestIndexingDominioInvalido(t *testing.T) {
	r := appConRastreador(t, routes.Deps{Crawl: &fakeCrawl{seeds: map[string]crawler.Seed{}}, Fetcher: crawler.NewFetcher("x")})
	cookie, csrf := sesionAdmin(t, r)
	rec := send(r, http.MethodPost, "/admin/indexing/robots", url.Values{"domain": {"   "}}, map[string]string{"X-CSRF-Token": csrf}, cookie)
	if !strings.Contains(rec.Body.String(), "Enter a valid domain") {
		t.Errorf("dominio vacío: %s", rec.Body.String())
	}
}

func TestIndexingIniciaYNoDuplica(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}}
	r := appConRastreador(t, routes.Deps{Crawl: fake, HostCheck: permitirLoopback})
	cookie, csrf := sesionAdmin(t, r)
	headers := map[string]string{"X-CSRF-Token": csrf}

	rec := send(r, http.MethodPost, "/admin/indexing/start", url.Values{"domain": {"https://ejemplo.org/"}}, headers, cookie)
	if !strings.Contains(rec.Body.String(), "Indexing started for ejemplo.org.") {
		t.Errorf("primera vez: %s", rec.Body.String())
	}
	if _, ok := fake.seeds["ejemplo.org"]; !ok {
		t.Error("el dominio debe quedar como semilla")
	}
	rec = send(r, http.MethodPost, "/admin/indexing/start", url.Values{"domain": {"https://ejemplo.org/"}}, headers, cookie)
	if !strings.Contains(rec.Body.String(), "already being indexed") {
		t.Errorf("segunda vez: %s", rec.Body.String())
	}
}

func TestIndexingProgresoMuestraCadaDominio(t *testing.T) {
	fake := &fakeCrawl{seeds: map[string]crawler.Seed{}, resumen: []crawler.HostSummary{{
		Host:         "ejemplo.org",
		States:       map[string]int{"done": 3, "pending": 2, "failed": 1},
		Documents:    4,
		LastActivity: time.Date(2026, 12, 7, 10, 30, 0, 0, time.UTC),
	}}}
	r := appConRastreador(t, routes.Deps{Crawl: fake})
	cookie, _ := sesionAdmin(t, r)

	rec := send(r, http.MethodGet, "/admin/indexing/progress", nil, nil, cookie)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "ejemplo.org") || !strings.Contains(body, "2026-12-07 10:30:00") {
		t.Errorf("progreso: status %d: %s", rec.Code, body)
	}
	if !strings.Contains(body, ">4<") {
		t.Errorf("debe mostrar los 4 documentos: %s", body)
	}

	fake.resumen = nil
	rec = send(r, http.MethodGet, "/admin/indexing/progress", nil, nil, cookie)
	if !strings.Contains(rec.Body.String(), "No domains yet") {
		t.Errorf("sin dominios: %s", rec.Body.String())
	}
}
