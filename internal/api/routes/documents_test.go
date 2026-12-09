package routes_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/storage"
)

const docID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type fakeIndex struct {
	items        []document.Summary
	lastQuery    string
	ultimaDup    bool
	lastLanguage string
}

func (f *fakeIndex) Counts(_ context.Context) (int, int, error) {
	return len(f.items), 0, nil
}

func (f *fakeIndex) List(_ context.Context, fl document.ListFilter, _, _ int) ([]document.Summary, int, error) {
	f.ultimaDup = fl.IncludeDuplicates
	f.lastQuery = fl.Query
	f.lastLanguage = fl.Language
	var out []document.Summary
	for _, s := range f.items {
		if (fl.Query == "" || strings.Contains(s.URL, fl.Query) || strings.Contains(s.Title, fl.Query)) &&
			(fl.Language == "" || s.Language == fl.Language) {
			out = append(out, s)
		}
	}
	return out, len(out), nil
}

func (f *fakeIndex) Languages(_ context.Context) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, s := range f.items {
		if s.Language != "" && !seen[s.Language] {
			seen[s.Language] = true
			out = append(out, s.Language)
		}
	}
	return out, nil
}

func (f *fakeIndex) Get(_ context.Context, id string) (document.Summary, error) {
	for _, s := range f.items {
		if s.ID == id {
			return s, nil
		}
	}
	return document.Summary{}, document.ErrNotFound
}

type fakeReader struct {
	doc storage.Document
	err error
}

func (f *fakeReader) GetDocument(_ context.Context, _ string) (storage.Document, error) {
	return f.doc, f.err
}

func muestra() []document.Summary {
	return []document.Summary{
		{ID: docID, URL: "https://example.org/guide", Title: "Go guide", Language: "es", Version: 2, ChunkCount: 5, UpdatedAt: time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC)},
		{ID: "bbbb" + docID[4:], URL: "https://other.org/", Title: "", Language: "en", Version: 1},
	}
}

func TestDocumentsRequiereSesion(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{DocIndex: &fakeIndex{}})
	rec := send(r, http.MethodGet, "/admin/documents", nil, nil, nil)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "/login") {
		t.Errorf("no session: status %d", rec.Code)
	}
}

func TestDocumentsListaYBusca(t *testing.T) {
	idx := &fakeIndex{items: muestra()}
	r := appWithCrawler(t, routes.Deps{DocIndex: idx})
	cookie, _ := adminSession(t, r)

	page := send(r, http.MethodGet, "/admin/documents", nil, nil, cookie)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `hx-get="/admin/documents-list`) {
		t.Fatalf("page: status %d", page.Code)
	}

	rec := send(r, http.MethodGet, "/admin/documents-list", nil, nil, cookie)
	body := rec.Body.String()
	if !strings.Contains(body, "Go guide") || !strings.Contains(body, "other.org") || !strings.Contains(body, "2 documents") {
		t.Errorf("list: %s", body)
	}

	rec = send(r, http.MethodGet, "/admin/documents-list?q=guide", nil, nil, cookie)
	if idx.lastQuery != "guide" || strings.Contains(rec.Body.String(), "other.org") || !strings.Contains(rec.Body.String(), "Go guide") {
		t.Errorf("search: q=%q, body %s", idx.lastQuery, rec.Body.String())
	}

	rec = send(r, http.MethodGet, "/admin/documents-list?q=nada", nil, nil, cookie)
	if !strings.Contains(rec.Body.String(), "No documents match") {
		t.Errorf("no matches: %s", rec.Body.String())
	}
}

func TestDocumentsDetalleMuestraContenidoEscapado(t *testing.T) {
	idx := &fakeIndex{items: muestra()}
	reader := &fakeReader{doc: storage.Document{ID: docID, Content: "Texto normal\n\n<script>alert(1)</script>", Metadata: map[string]any{"source": "html"}}}
	r := appWithCrawler(t, routes.Deps{DocIndex: idx, DocReader: reader})
	cookie, _ := adminSession(t, r)

	rec := send(r, http.MethodGet, "/admin/documents/"+docID, nil, nil, cookie)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Go guide") || !strings.Contains(body, "source: html") {
		t.Fatalf("detalle: status %d: %s", rec.Code, body)
	}
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Error("raw HTML in the content must not reach the page")
	}
	if !strings.Contains(body, "Texto normal") {
		t.Error("the text of the content must still be shown")
	}
}

func TestDocumentsDetalleRenderizaMarkdown(t *testing.T) {
	idx := &fakeIndex{items: muestra()}
	reader := &fakeReader{doc: storage.Document{ID: docID, Content: "## Titulo\n\n**negrita** y [enlace](https://a.org)", Metadata: map[string]any{"source": "markdown"}}}
	r := appWithCrawler(t, routes.Deps{DocIndex: idx, DocReader: reader})
	cookie, _ := adminSession(t, r)

	body := send(r, http.MethodGet, "/admin/documents/"+docID, nil, nil, cookie).Body.String()
	for _, want := range []string{"<h2>Titulo</h2>", "<strong>negrita</strong>", `href="https://a.org"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the markdown must be rendered: missing %q", want)
		}
	}
	if strings.Contains(body, "## Titulo") {
		t.Error("the raw markdown must not be shown")
	}
}

func TestDocumentsDetalleSinAlmacenamientoAvisa(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{DocIndex: &fakeIndex{items: muestra()}})
	cookie, _ := adminSession(t, r)
	rec := send(r, http.MethodGet, "/admin/documents/"+docID, nil, nil, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "configure storage") {
		t.Errorf("no storage: status %d", rec.Code)
	}
}

func TestDocumentsDetalleInexistenteOIdInvalido(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{DocIndex: &fakeIndex{items: muestra()}, DocReader: &fakeReader{}})
	cookie, _ := adminSession(t, r)
	if rec := send(r, http.MethodGet, "/admin/documents/"+strings.Repeat("c", 64), nil, nil, cookie); rec.Code != http.StatusNotFound {
		t.Errorf("inexistente: status %d", rec.Code)
	}
	if rec := send(r, http.MethodGet, "/admin/documents/../../x", nil, nil, cookie); rec.Code == http.StatusOK {
		t.Errorf("an invalid id must show nothing: status %d", rec.Code)
	}
}

func TestDocumentsOcultaDuplicadosPorDefecto(t *testing.T) {
	idx := &fakeIndex{items: muestra()}
	r := appWithCrawler(t, routes.Deps{DocIndex: idx})
	cookie, _ := adminSession(t, r)
	rec := send(r, http.MethodGet, "/admin/documents-list", nil, nil, cookie)
	if idx.ultimaDup || !strings.Contains(rec.Body.String(), "show duplicates") {
		t.Errorf("by default duplicates must not be included: %s", rec.Body.String())
	}
	rec = send(r, http.MethodGet, "/admin/documents-list?duplicates=1", nil, nil, cookie)
	if !idx.ultimaDup || !strings.Contains(rec.Body.String(), "hide duplicates") {
		t.Errorf("with duplicates=1 they must be included: %s", rec.Body.String())
	}
}

func TestDocumentsSinBaseDeDatosAvisa(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{})
	cookie, _ := adminSession(t, r)
	rec := send(r, http.MethodGet, "/admin/documents", nil, nil, cookie)
	if !strings.Contains(rec.Body.String(), "database.url") {
		t.Errorf("no database must warn: %s", rec.Body.String())
	}
}

func TestDocumentsFiltraPorIdioma(t *testing.T) {
	idx := &fakeIndex{items: muestra()}
	r := appWithCrawler(t, routes.Deps{DocIndex: idx})
	cookie, _ := adminSession(t, r)

	rec := send(r, http.MethodGet, "/admin/documents-list?language=es", nil, nil, cookie)
	body := rec.Body.String()
	if idx.lastLanguage != "es" || strings.Contains(body, "other.org") || !strings.Contains(body, "Go guide") {
		t.Errorf("language filter es: language=%q, body %s", idx.lastLanguage, body)
	}
	if !strings.Contains(body, "in es") {
		t.Errorf("the count must show the language: %s", body)
	}
	// The pagination and duplicates links keep the language.
	rec = send(r, http.MethodGet, "/admin/documents-list?language=es&duplicates=1", nil, nil, cookie)
	if !strings.Contains(rec.Body.String(), "language=es") {
		t.Errorf("the links must keep the language: %s", rec.Body.String())
	}

	page := send(r, http.MethodGet, "/admin/documents?language=en", nil, nil, cookie)
	if !strings.Contains(page.Body.String(), `<option value="en" selected>`) {
		t.Errorf("the selector must show the chosen language: %s", page.Body.String())
	}
}
