package routes_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"testing"

	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/search"
	"github.com/onnasoft/atlas/internal/storage"
)

// fakeBusqueda registra las consultas que recibe y responde con una página fija o un error.
type fakeBusqueda struct {
	mu       sync.Mutex
	consulta search.Query
	err      error
	hibrida  bool // true si la última consulta llegó por HybridSearch
}

func (f *fakeBusqueda) HybridSearch(ctx context.Context, q search.Query) (search.Page, error) {
	page, err := f.LexicalSearch(ctx, q)
	f.mu.Lock()
	f.hibrida = true
	f.mu.Unlock()
	return page, err
}

func (f *fakeBusqueda) LexicalSearch(_ context.Context, q search.Query) (search.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.consulta = q
	f.hibrida = false
	if f.err != nil {
		return search.Page{}, f.err
	}
	return search.Page{
		Hits:   []search.Hit{{DocumentID: "d1", URL: "https://a.org/", Title: "A", Snippet: "hola <mark>mundo</mark>", Score: 1.5}},
		Total:  1,
		Limit:  q.Limit,
		Offset: q.Offset,
	}, nil
}

func TestBusquedaRequiereSesionJSON(t *testing.T) {
	r := appConRastreador(t, routes.Deps{Search: &fakeBusqueda{}})
	rec := send(r, http.MethodGet, "/api/v1/search?q=hola", nil, nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("sin sesión: status %d, quiero 401", rec.Code)
	}
	if rec.Header().Get("Location") != "" {
		t.Error("la API no debe redirigir al login")
	}
}

func TestBusquedaRespondeConResultadosYFiltros(t *testing.T) {
	fake := &fakeBusqueda{}
	r := appConRastreador(t, routes.Deps{Search: fake})
	cookie, _ := sesionAdmin(t, r)

	rec := send(r, http.MethodGet, "/api/v1/search?q=%22cach%C3%A9+del+navegador%22&limit=5&offset=10&source=html&url_prefix=https://a.org/", nil, nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Query   string       `json:"query"`
		Results []search.Hit `json:"results"`
		Total   int          `json:"total"`
		Limit   int          `json:"limit"`
		Offset  int          `json:"offset"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 1 || len(body.Results) != 1 || body.Results[0].Snippet != "hola <mark>mundo</mark>" {
		t.Errorf("respuesta: %+v", body)
	}
	if body.Limit != 5 || body.Offset != 10 {
		t.Errorf("paginación en la respuesta: limit %d offset %d", body.Limit, body.Offset)
	}
	want := search.Query{Text: `"caché del navegador"`, Limit: 5, Offset: 10, Source: "html", URLPrefix: "https://a.org/"}
	if fake.consulta != want {
		t.Errorf("consulta enviada = %+v, quiero %+v", fake.consulta, want)
	}
}

func TestBusquedaValidaParametros(t *testing.T) {
	r := appConRastreador(t, routes.Deps{Search: &fakeBusqueda{}})
	cookie, _ := sesionAdmin(t, r)
	casos := []string{
		"/api/v1/search",
		"/api/v1/search?q=%20%20",
		"/api/v1/search?q=x&limit=0",
		"/api/v1/search?q=x&limit=51",
		"/api/v1/search?q=x&limit=abc",
		"/api/v1/search?q=x&offset=-1",
		"/api/v1/search?q=x&offset=20000",
		"/api/v1/search?q=x&source=pdf",
		"/api/v1/search?q=x&url_prefix=ftp://x",
	}
	for _, path := range casos {
		if rec := send(r, http.MethodGet, path, nil, nil, cookie); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, quiero 400", path, rec.Code)
		}
	}
}

func TestBusquedaSinAlmacenamientoResponde503(t *testing.T) {
	r := appConRastreador(t, routes.Deps{})
	cookie, _ := sesionAdmin(t, r)
	if rec := send(r, http.MethodGet, "/api/v1/search?q=x", nil, nil, cookie); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d, quiero 503", rec.Code)
	}
}

func TestBusquedaPropagaErroresDelAlmacenamiento(t *testing.T) {
	// Un 400 del servicio (consulta rechazada) llega como 400 con su mensaje.
	fake := &fakeBusqueda{err: &storage.APIError{Status: http.StatusBadRequest, Message: "query no puede estar vacía"}}
	r := appConRastreador(t, routes.Deps{Search: fake})
	s, _ := sesionAdmin(t, r)
	rec := send(r, http.MethodGet, "/api/v1/search?q=x", nil, nil, s)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("400 del servicio: status %d", rec.Code)
	}

	// Cualquier otro fallo es un 502: el almacenamiento no respondió.
	fake.err = errors.New("conexión rechazada")
	if rec := send(r, http.MethodGet, "/api/v1/search?q=x", nil, nil, s); rec.Code != http.StatusBadGateway {
		t.Errorf("fallo de red: status %d, quiero 502", rec.Code)
	}
}

func TestBusquedaFiltraPorIdioma(t *testing.T) {
	fake := &fakeBusqueda{}
	r := appConRastreador(t, routes.Deps{Search: fake})
	cookie, _ := sesionAdmin(t, r)

	rec := send(r, http.MethodGet, "/api/v1/search?q=hola&language=ES-mx", nil, nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if fake.consulta.Language != "es" {
		t.Errorf("idioma enviado = %q, quiero es", fake.consulta.Language)
	}

	fake.consulta = search.Query{}
	if rec := send(r, http.MethodGet, "/api/v1/search?q=hola", nil, nil, cookie); rec.Code != http.StatusOK || fake.consulta.Language != "" {
		t.Errorf("sin idioma: status %d, idioma %q", rec.Code, fake.consulta.Language)
	}

	for _, malo := range []string{"español", "e", "en1"} {
		rec := send(r, http.MethodGet, "/api/v1/search?q=hola&language="+url.QueryEscape(malo), nil, nil, cookie)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("language=%q: status %d, quiero 400", malo, rec.Code)
		}
	}
}
