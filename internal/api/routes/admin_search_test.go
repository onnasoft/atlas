package routes_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/onnasoft/atlas/internal/api/routes"
)

func TestAdminBusquedaPaginaYResultados(t *testing.T) {
	b := &fakeSearch{}
	r := appWithCrawler(t, routes.Deps{Search: b})
	cookie, _ := adminSession(t, r)

	page := send(r, http.MethodGet, "/admin/search", nil, nil, cookie)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `hx-get="/admin/search-results"`) {
		t.Fatalf("page: status %d", page.Code)
	}
	if !strings.Contains(page.Body.String(), `aria-current="page"`) {
		t.Errorf("the Search link must be active on its own page")
	}

	rec := send(r, http.MethodGet, "/admin/search-results?q=mundo", nil, nil, cookie)
	body := rec.Body.String()
	if b.query.Text != "mundo" || b.query.Limit != 20 {
		t.Errorf("query sent to storage: %+v", b.query)
	}
	if !strings.Contains(body, "hola <mark>mundo</mark>") || !strings.Contains(body, "1 result") {
		t.Errorf("results: %s", body)
	}
}

func TestAdminBusquedaEscapaElTextoDeLasPaginas(t *testing.T) {
	b := &fakeSearch{}
	r := appWithCrawler(t, routes.Deps{Search: b})
	cookie, _ := adminSession(t, r)

	// The query is shown escaped and the chunk only keeps its <mark> tags.
	rec := send(r, http.MethodGet, "/admin/search-results?q=%3Cscript%3Ex", nil, nil, cookie)
	if strings.Contains(rec.Body.String(), "<script>x") {
		t.Errorf("the query must be escaped: %s", rec.Body.String())
	}
}

func TestAdminBusquedaFiltraPorIdiomaYModoHibrido(t *testing.T) {
	b := &fakeSearch{}
	r := appWithCrawler(t, routes.Deps{Search: b, DocIndex: &fakeIndex{items: muestra()}})
	cookie, _ := adminSession(t, r)

	page := send(r, http.MethodGet, "/admin/search?q=guide", nil, nil, cookie)
	if !strings.Contains(page.Body.String(), `<option value="en">en</option>`) || !strings.Contains(page.Body.String(), `<option value="es">es</option>`) {
		t.Errorf("the language selector must list the index's languages: %s", page.Body.String())
	}

	rec := send(r, http.MethodGet, "/admin/search-results?q=guide&mode=hybrid&language=es", nil, nil, cookie)
	if !b.hybrid || b.query.Language != "es" {
		t.Errorf("hybrid+es: hybrid=%v, query %+v", b.hybrid, b.query)
	}
	if !strings.Contains(rec.Body.String(), "hybrid, top") || !strings.Contains(rec.Body.String(), "in es") {
		t.Errorf("hybrid results: %s", rec.Body.String())
	}

	send(r, http.MethodGet, "/admin/search-results?q=guide&mode=lexical&language=en", nil, nil, cookie)
	if b.hybrid || b.query.Language != "en" {
		t.Errorf("lexical+en: hybrid=%v, query %+v", b.hybrid, b.query)
	}
	// An unknown mode uses lexical search.
	send(r, http.MethodGet, "/admin/search-results?q=guide&mode=raro", nil, nil, cookie)
	if b.hybrid {
		t.Errorf("an unknown mode must use lexical search")
	}
}

func TestAdminBusquedaSinConsultaNoLlamaAlAlmacenamiento(t *testing.T) {
	b := &fakeSearch{}
	r := appWithCrawler(t, routes.Deps{Search: b})
	cookie, _ := adminSession(t, r)

	rec := send(r, http.MethodGet, "/admin/search-results?q=%20%20", nil, nil, cookie)
	if rec.Code != http.StatusOK || b.query.Text != "" {
		t.Errorf("empty query: status %d, query %+v", rec.Code, b.query)
	}
}

func TestAdminBusquedaAvisaSiElAlmacenamientoFalla(t *testing.T) {
	b := &fakeSearch{err: errors.New("connection refused")}
	r := appWithCrawler(t, routes.Deps{Search: b})
	cookie, _ := adminSession(t, r)

	rec := send(r, http.MethodGet, "/admin/search-results?q=mundo", nil, nil, cookie)
	if !strings.Contains(rec.Body.String(), "Storage did not respond to the search.") {
		t.Errorf("must report the failure: %s", rec.Body.String())
	}
}

func TestAdminBusquedaSinAlmacenamientoAvisa(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{})
	cookie, _ := adminSession(t, r)

	page := send(r, http.MethodGet, "/admin/search", nil, nil, cookie)
	if !strings.Contains(page.Body.String(), "configure storage in atlas.yaml") {
		t.Errorf("no storage must warn: %s", page.Body.String())
	}
}
