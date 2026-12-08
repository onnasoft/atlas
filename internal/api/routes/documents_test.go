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

const idDoc = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

type fakeIndex struct {
	items      []document.Summary
	ultimaQ    string
	ultimaDup  bool
	ultimoIdio string
}

func (f *fakeIndex) Counts(_ context.Context) (int, int, error) {
	return len(f.items), 0, nil
}

func (f *fakeIndex) List(_ context.Context, fl document.ListFilter, _, _ int) ([]document.Summary, int, error) {
	f.ultimaDup = fl.IncludeDuplicates
	f.ultimaQ = fl.Query
	f.ultimoIdio = fl.Language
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
		{ID: idDoc, URL: "https://ejemplo.org/guia", Title: "Guía de Go", Language: "es", Version: 2, ChunkCount: 5, UpdatedAt: time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC)},
		{ID: "bbbb" + idDoc[4:], URL: "https://otro.org/", Title: "", Language: "en", Version: 1},
	}
}

func TestDocumentsRequiereSesion(t *testing.T) {
	r := appConRastreador(t, routes.Deps{DocIndex: &fakeIndex{}})
	rec := send(r, http.MethodGet, "/admin/documents", nil, nil, nil)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "/login") {
		t.Errorf("sin sesión: status %d", rec.Code)
	}
}

func TestDocumentsListaYBusca(t *testing.T) {
	idx := &fakeIndex{items: muestra()}
	r := appConRastreador(t, routes.Deps{DocIndex: idx})
	cookie, _ := sesionAdmin(t, r)

	page := send(r, http.MethodGet, "/admin/documents", nil, nil, cookie)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `hx-get="/admin/documents-list`) {
		t.Fatalf("página: status %d", page.Code)
	}

	rec := send(r, http.MethodGet, "/admin/documents-list", nil, nil, cookie)
	body := rec.Body.String()
	if !strings.Contains(body, "Guía de Go") || !strings.Contains(body, "otro.org") || !strings.Contains(body, "2 documents") {
		t.Errorf("lista: %s", body)
	}

	rec = send(r, http.MethodGet, "/admin/documents-list?q=guia", nil, nil, cookie)
	if idx.ultimaQ != "guia" || strings.Contains(rec.Body.String(), "otro.org") || !strings.Contains(rec.Body.String(), "Guía de Go") {
		t.Errorf("búsqueda: q=%q, body %s", idx.ultimaQ, rec.Body.String())
	}

	rec = send(r, http.MethodGet, "/admin/documents-list?q=nada", nil, nil, cookie)
	if !strings.Contains(rec.Body.String(), "No documents match") {
		t.Errorf("sin coincidencias: %s", rec.Body.String())
	}
}

func TestDocumentsDetalleMuestraContenidoEscapado(t *testing.T) {
	idx := &fakeIndex{items: muestra()}
	reader := &fakeReader{doc: storage.Document{ID: idDoc, Content: "<script>alert(1)</script> texto", Metadata: map[string]any{"source": "html"}}}
	r := appConRastreador(t, routes.Deps{DocIndex: idx, DocReader: reader})
	cookie, _ := sesionAdmin(t, r)

	rec := send(r, http.MethodGet, "/admin/documents/"+idDoc, nil, nil, cookie)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Guía de Go") || !strings.Contains(body, "source: html") {
		t.Fatalf("detalle: status %d: %s", rec.Code, body)
	}
	if strings.Contains(body, "<script>alert(1)</script>") || !strings.Contains(body, "&lt;script&gt;") {
		t.Error("el contenido debe mostrarse escapado")
	}
}

func TestDocumentsDetalleSinAlmacenamientoAvisa(t *testing.T) {
	r := appConRastreador(t, routes.Deps{DocIndex: &fakeIndex{items: muestra()}})
	cookie, _ := sesionAdmin(t, r)
	rec := send(r, http.MethodGet, "/admin/documents/"+idDoc, nil, nil, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "configure storage") {
		t.Errorf("sin almacenamiento: status %d", rec.Code)
	}
}

func TestDocumentsDetalleInexistenteOIdInvalido(t *testing.T) {
	r := appConRastreador(t, routes.Deps{DocIndex: &fakeIndex{items: muestra()}, DocReader: &fakeReader{}})
	cookie, _ := sesionAdmin(t, r)
	if rec := send(r, http.MethodGet, "/admin/documents/"+strings.Repeat("c", 64), nil, nil, cookie); rec.Code != http.StatusNotFound {
		t.Errorf("inexistente: status %d", rec.Code)
	}
	if rec := send(r, http.MethodGet, "/admin/documents/../../x", nil, nil, cookie); rec.Code == http.StatusOK {
		t.Errorf("id inválido no debe mostrar nada: status %d", rec.Code)
	}
}

func TestDocumentsOcultaDuplicadosPorDefecto(t *testing.T) {
	idx := &fakeIndex{items: muestra()}
	r := appConRastreador(t, routes.Deps{DocIndex: idx})
	cookie, _ := sesionAdmin(t, r)
	rec := send(r, http.MethodGet, "/admin/documents-list", nil, nil, cookie)
	if idx.ultimaDup || !strings.Contains(rec.Body.String(), "show duplicates") {
		t.Errorf("por defecto no deben incluirse duplicados: %s", rec.Body.String())
	}
	rec = send(r, http.MethodGet, "/admin/documents-list?duplicates=1", nil, nil, cookie)
	if !idx.ultimaDup || !strings.Contains(rec.Body.String(), "hide duplicates") {
		t.Errorf("con duplicates=1 deben incluirse: %s", rec.Body.String())
	}
}

func TestDocumentsSinBaseDeDatosAvisa(t *testing.T) {
	r := appConRastreador(t, routes.Deps{})
	cookie, _ := sesionAdmin(t, r)
	rec := send(r, http.MethodGet, "/admin/documents", nil, nil, cookie)
	if !strings.Contains(rec.Body.String(), "database.url") {
		t.Errorf("sin base de datos debe avisar: %s", rec.Body.String())
	}
}

func TestDocumentsFiltraPorIdioma(t *testing.T) {
	idx := &fakeIndex{items: muestra()}
	r := appConRastreador(t, routes.Deps{DocIndex: idx})
	cookie, _ := sesionAdmin(t, r)

	rec := send(r, http.MethodGet, "/admin/documents-list?language=es", nil, nil, cookie)
	body := rec.Body.String()
	if idx.ultimoIdio != "es" || strings.Contains(body, "otro.org") || !strings.Contains(body, "Guía de Go") {
		t.Errorf("filtro es: idioma=%q, body %s", idx.ultimoIdio, body)
	}
	if !strings.Contains(body, "in es") {
		t.Errorf("la cuenta debe indicar el idioma: %s", body)
	}
	// El enlace de paginación y el de duplicados conservan el idioma.
	rec = send(r, http.MethodGet, "/admin/documents-list?language=es&duplicates=1", nil, nil, cookie)
	if !strings.Contains(rec.Body.String(), "language=es") {
		t.Errorf("los enlaces deben conservar el idioma: %s", rec.Body.String())
	}

	page := send(r, http.MethodGet, "/admin/documents?language=en", nil, nil, cookie)
	if !strings.Contains(page.Body.String(), `<option value="en" selected>`) {
		t.Errorf("el selector debe mostrar el idioma elegido: %s", page.Body.String())
	}
}
