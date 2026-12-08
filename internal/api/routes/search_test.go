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

// fakeSearch records the queries it receives and answers with a fixed page or an error.
type fakeSearch struct {
	mu     sync.Mutex
	query  search.Query
	err    error
	hybrid bool // true if the last query arrived through HybridSearch
}

func (f *fakeSearch) HybridSearch(ctx context.Context, q search.Query) (search.Page, error) {
	page, err := f.LexicalSearch(ctx, q)
	f.mu.Lock()
	f.hybrid = true
	f.mu.Unlock()
	return page, err
}

func (f *fakeSearch) LexicalSearch(_ context.Context, q search.Query) (search.Page, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.query = q
	f.hybrid = false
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
	r := appWithCrawler(t, routes.Deps{Search: &fakeSearch{}})
	rec := send(r, http.MethodGet, "/api/v1/search?q=hola", nil, nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no session: status %d, want 401", rec.Code)
	}
	if rec.Header().Get("Location") != "" {
		t.Error("the API must not redirect to login")
	}
}

func TestBusquedaRespondeConResultadosYFiltros(t *testing.T) {
	fake := &fakeSearch{}
	r := appWithCrawler(t, routes.Deps{Search: fake})
	cookie, _ := adminSession(t, r)

	rec := send(r, http.MethodGet, "/api/v1/search?q=%22browser+cache%22&limit=5&offset=10&source=html&url_prefix=https://a.org/", nil, nil, cookie)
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
		t.Errorf("pagination in the response: limit %d offset %d", body.Limit, body.Offset)
	}
	want := search.Query{Text: `"browser cache"`, Limit: 5, Offset: 10, Source: "html", URLPrefix: "https://a.org/"}
	if fake.query != want {
		t.Errorf("query enviada = %+v, want %+v", fake.query, want)
	}
}

func TestBusquedaValidaParametros(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{Search: &fakeSearch{}})
	cookie, _ := adminSession(t, r)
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
			t.Errorf("%s: status %d, want 400", path, rec.Code)
		}
	}
}

func TestBusquedaSinAlmacenamientoResponde503(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{})
	cookie, _ := adminSession(t, r)
	if rec := send(r, http.MethodGet, "/api/v1/search?q=x", nil, nil, cookie); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503", rec.Code)
	}
}

func TestBusquedaPropagaErroresDelAlmacenamiento(t *testing.T) {
	// A 400 from the service (query rejected) arrives as a 400 with its message.
	fake := &fakeSearch{err: &storage.APIError{Status: http.StatusBadRequest, Message: "query cannot be empty"}}
	r := appWithCrawler(t, routes.Deps{Search: fake})
	s, _ := adminSession(t, r)
	rec := send(r, http.MethodGet, "/api/v1/search?q=x", nil, nil, s)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("400 from the service: status %d", rec.Code)
	}

	// Any other failure is a 502: the storage did not respond.
	fake.err = errors.New("connection refused")
	if rec := send(r, http.MethodGet, "/api/v1/search?q=x", nil, nil, s); rec.Code != http.StatusBadGateway {
		t.Errorf("fallo de red: status %d, want 502", rec.Code)
	}
}

func TestBusquedaFiltraPorIdioma(t *testing.T) {
	fake := &fakeSearch{}
	r := appWithCrawler(t, routes.Deps{Search: fake})
	cookie, _ := adminSession(t, r)

	rec := send(r, http.MethodGet, "/api/v1/search?q=hola&language=ES-mx", nil, nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if fake.query.Language != "es" {
		t.Errorf("language sent = %q, want es", fake.query.Language)
	}

	fake.query = search.Query{}
	if rec := send(r, http.MethodGet, "/api/v1/search?q=hola", nil, nil, cookie); rec.Code != http.StatusOK || fake.query.Language != "" {
		t.Errorf("no language: status %d, language %q", rec.Code, fake.query.Language)
	}

	for _, bad := range []string{"español", "e", "en1"} {
		rec := send(r, http.MethodGet, "/api/v1/search?q=hola&language="+url.QueryEscape(bad), nil, nil, cookie)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("language=%q: status %d, want 400", bad, rec.Code)
		}
	}
}
