package routes_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/relevance"
	"github.com/onnasoft/atlas/internal/search"
)

// buscadorRelevancia devuelve siempre los mismos resultados.
type buscadorRelevancia struct{}

func (b buscadorRelevancia) HybridSearch(ctx context.Context, q search.Query) (search.Page, error) {
	return b.LexicalSearch(ctx, q)
}

func (buscadorRelevancia) LexicalSearch(_ context.Context, q search.Query) (search.Page, error) {
	return search.Page{Hits: []search.Hit{
		{ChunkID: "c1", DocumentID: "d1", URL: "https://a.org/cache", Title: "Caché <b>HTTP</b>",
			Heading: "Intro", Snippet: "la <mark>caché</mark> <script>alert(1)</script>", Score: 2.5},
		{ChunkID: "c2", DocumentID: "d2", URL: "https://a.org/otra", Title: "Otra", Snippet: "texto", Score: 1},
	}}, nil
}

// almacenRelevancia guarda juicios en memoria y registra las llamadas.
type almacenRelevancia struct {
	mu     sync.Mutex
	notas  map[string]map[string]relevance.Grade
	errSet error
}

func (a *almacenRelevancia) Set(_ context.Context, j relevance.Judgment) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.errSet != nil {
		return a.errSet
	}
	if a.notas == nil {
		a.notas = map[string]map[string]relevance.Grade{}
	}
	if a.notas[j.Query] == nil {
		a.notas[j.Query] = map[string]relevance.Grade{}
	}
	a.notas[j.Query][j.ChunkID] = j.Grade
	return nil
}

func (a *almacenRelevancia) Clear(_ context.Context, query, chunkID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.notas[query], chunkID)
	return nil
}

func (a *almacenRelevancia) ForQuery(_ context.Context, query string) (map[string]relevance.Grade, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]relevance.Grade{}
	for k, v := range a.notas[query] {
		out[k] = v
	}
	return out, nil
}

func (a *almacenRelevancia) Queries(_ context.Context) ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var qs []string
	for q, m := range a.notas {
		if len(m) > 0 {
			qs = append(qs, q)
		}
	}
	return qs, nil
}

func TestRelevanciaRequiereSesion(t *testing.T) {
	r := appConRastreador(t, routes.Deps{Search: buscadorRelevancia{}, Judgments: &almacenRelevancia{}})
	rec := send(r, http.MethodGet, "/admin/relevance?q=cache", nil, nil, nil)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "/login") {
		t.Errorf("sin sesión: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestRelevanciaMuestraResultadosEscapados(t *testing.T) {
	r := appConRastreador(t, routes.Deps{Search: buscadorRelevancia{}, Judgments: &almacenRelevancia{}})
	cookie, _ := sesionAdmin(t, r)

	rec := send(r, http.MethodGet, "/admin/relevance?q=cach%C3%A9", nil, nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `la <mark>caché</mark>`) {
		t.Error("el fragmento debe conservar sus marcas <mark>")
	}
	if strings.Contains(body, "<script>alert(1)</script>") || strings.Contains(body, "<b>HTTP</b>") {
		t.Error("el texto de las páginas rastreadas no debe interpretarse como HTML")
	}
	if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Error("el script debe aparecer escapado")
	}
	for _, valor := range []string{`name="grade" value="0"`, `name="grade" value="2"`, `name="grade" value="clear"`} {
		if !strings.Contains(body, valor) {
			t.Errorf("falta el botón %s", valor)
		}
	}
	if !strings.Contains(body, `hx-get="/admin/relevance/report"`) {
		t.Error("la página debe cargar el informe")
	}
}

func TestRelevanciaSinBaseDeDatosAvisa(t *testing.T) {
	r := appConRastreador(t, routes.Deps{Search: buscadorRelevancia{}})
	cookie, _ := sesionAdmin(t, r)
	rec := send(r, http.MethodGet, "/admin/relevance?q=x", nil, nil, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "database.url") {
		t.Errorf("sin base de datos debe avisar: status %d", rec.Code)
	}
}

func TestRelevanciaGuardaYLimpiaJuicios(t *testing.T) {
	almacen := &almacenRelevancia{}
	r := appConRastreador(t, routes.Deps{Search: buscadorRelevancia{}, Judgments: almacen})
	cookie, csrf := sesionAdmin(t, r)
	headers := map[string]string{"X-CSRF-Token": csrf}

	form := url.Values{"query": {"caché"}, "chunk_id": {"c1"}, "document_id": {"d1"}, "url": {"https://a.org/cache"}, "grade": {"2"}}
	rec := send(r, http.MethodPost, "/admin/relevance/judgment", form, headers, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("juicio: status %d: %s", rec.Code, rec.Body.String())
	}
	if almacen.notas["caché"]["c1"] != 2 {
		t.Errorf("nota guardada = %v", almacen.notas)
	}
	if !strings.Contains(rec.Body.String(), `id="juez-c1"`) || !strings.Contains(rec.Body.String(), `aria-pressed="true"`) {
		t.Errorf("la respuesta debe ser el formulario de la fila con la nota marcada: %s", rec.Body.String())
	}

	form.Set("grade", "clear")
	rec = send(r, http.MethodPost, "/admin/relevance/judgment", form, headers, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("limpiar: status %d", rec.Code)
	}
	if _, ok := almacen.notas["caché"]["c1"]; ok {
		t.Error("clear debe quitar el juicio")
	}

	form.Set("grade", "7")
	if rec := send(r, http.MethodPost, "/admin/relevance/judgment", form, headers, cookie); rec.Code != http.StatusBadRequest {
		t.Errorf("nota 7: status %d, quiero 400", rec.Code)
	}
	form.Set("grade", "1")
	form.Set("query", "")
	if rec := send(r, http.MethodPost, "/admin/relevance/judgment", form, headers, cookie); rec.Code != http.StatusBadRequest {
		t.Errorf("consulta vacía: status %d, quiero 400", rec.Code)
	}
}

func TestRelevanciaJuicioRequiereCSRF(t *testing.T) {
	almacen := &almacenRelevancia{}
	r := appConRastreador(t, routes.Deps{Search: buscadorRelevancia{}, Judgments: almacen})
	cookie, _ := sesionAdmin(t, r)
	form := url.Values{"query": {"x"}, "chunk_id": {"c1"}, "grade": {"1"}}
	rec := send(r, http.MethodPost, "/admin/relevance/judgment", form, nil, cookie)
	if rec.Code == http.StatusOK {
		t.Error("un juicio sin token CSRF no debe guardarse")
	}
	if len(almacen.notas) != 0 {
		t.Errorf("no debe haber juicios: %v", almacen.notas)
	}
}

func TestRelevanciaInformeCalculaMetricas(t *testing.T) {
	almacen := &almacenRelevancia{notas: map[string]map[string]relevance.Grade{
		"caché": {"c1": 2, "c3": 1},
	}}
	r := appConRastreador(t, routes.Deps{Search: buscadorRelevancia{}, Judgments: almacen})
	cookie, _ := sesionAdmin(t, r)

	rec := send(r, http.MethodGet, "/admin/relevance/report", nil, nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("informe: status %d", rec.Code)
	}
	body := rec.Body.String()
	// c1 (muy relevante) es el primer resultado: MRR = 1. c3 no se devuelve: recall = 1/2.
	if !strings.Contains(body, ">1.000<") || !strings.Contains(body, ">0.500<") {
		t.Errorf("informe sin las métricas esperadas: %s", body)
	}
	if !strings.Contains(body, "/admin/relevance?q=cach%C3%A9") {
		t.Error("el informe debe enlazar cada consulta para abrirla")
	}
}

// buscadorMixto devuelve resultados distintos en léxico y en híbrido, con un fragmento repetido.
type buscadorMixto struct{}

func (buscadorMixto) LexicalSearch(_ context.Context, q search.Query) (search.Page, error) {
	return search.Page{Hits: []search.Hit{
		{ChunkID: "c1", DocumentID: "d1", URL: "https://a.org/1", Title: "Uno", Snippet: "x"},
		{ChunkID: "c2", DocumentID: "d2", URL: "https://a.org/2", Title: "Dos", Snippet: "y"},
	}}, nil
}

func (buscadorMixto) HybridSearch(_ context.Context, q search.Query) (search.Page, error) {
	return search.Page{Hits: []search.Hit{
		{ChunkID: "c3", DocumentID: "d3", URL: "https://a.org/3", Title: "Tres", Snippet: "z"},
		{ChunkID: "c1", DocumentID: "d1", URL: "https://a.org/1", Title: "Uno", Snippet: "x"},
	}}, nil
}

func TestRelevanciaJuegaConLaUnionDeLexicoEHibrido(t *testing.T) {
	almacen := &almacenRelevancia{}
	r := appConRastreador(t, routes.Deps{Search: buscadorMixto{}, Judgments: almacen})
	cookie, _ := sesionAdmin(t, r)

	rec := send(r, http.MethodGet, "/admin/relevance?q=caché", nil, nil, cookie)
	body := rec.Body.String()
	for _, id := range []string{`id="fila-c1"`, `id="fila-c2"`, `id="fila-c3"`} {
		if strings.Count(body, id) != 1 {
			t.Errorf("%s debe aparecer una vez en la lista de juicio; body: %s", id, body)
		}
	}
	// Sin puntaje ni origen visible: quien juzga no ve de qué modo vino cada resultado.
	if strings.Contains(body, `title="Search score"`) {
		t.Error("la lista de juicio no debe mostrar el puntaje de búsqueda")
	}
}
