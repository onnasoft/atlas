package store_test

import (
	"errors"
	"testing"

	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

func guardarDocumento(t *testing.T, docs *store.Documents, url string) document.Document {
	t.Helper()
	doc := docPrueba(url, "contenido de "+url)
	rec, err := docs.Lookup(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := docs.Commit(t.Context(), doc, rec); err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestDocumentsListFiltraYPagina(t *testing.T) {
	pool := storetest.Pool(t)
	docs := store.NewDocuments(pool)
	guardarDocumento(t, docs, "https://ejemplo.org/guia")
	guardarDocumento(t, docs, "https://ejemplo.org/api")
	guardarDocumento(t, docs, "https://otro.net/100%")

	todos, total, err := docs.List(t.Context(), "", false, 10, 0)
	if err != nil || total != 3 || len(todos) != 3 {
		t.Fatalf("sin filtro: total %d, filas %d, err %v", total, len(todos), err)
	}
	pagina, total, err := docs.List(t.Context(), "", false, 1, 1)
	if err != nil || total != 3 || len(pagina) != 1 {
		t.Errorf("segunda página: total %d, filas %d, err %v", total, len(pagina), err)
	}

	_, total, _ = docs.List(t.Context(), "ejemplo.org", false, 10, 0)
	if total != 2 {
		t.Errorf("filtro por dominio: total %d, quiero 2", total)
	}
	// Los comodines de LIKE se buscan literales: "%" solo encuentra la URL que lo contiene.
	coincidencias, total, _ := docs.List(t.Context(), "%", false, 10, 0)
	if total != 1 || coincidencias[0].URL != "https://otro.net/100%" {
		t.Errorf("'%%' debe ser literal: total %d, %+v", total, coincidencias)
	}
}

func TestDocumentsGetDevuelveFichaOFaltante(t *testing.T) {
	pool := storetest.Pool(t)
	docs := store.NewDocuments(pool)
	doc := guardarDocumento(t, docs, "https://ejemplo.org/guia")

	s, err := docs.Get(t.Context(), doc.ID)
	if err != nil || s.URL != "https://ejemplo.org/guia" || s.Version != 1 {
		t.Errorf("Get = %+v, %v", s, err)
	}
	if _, err := docs.Get(t.Context(), "nope"); !errors.Is(err, document.ErrNotFound) {
		t.Errorf("Get inexistente: err = %v", err)
	}
}

func TestDocumentsListOcultaDuplicadosYLosCuenta(t *testing.T) {
	pool := storetest.Pool(t)
	docs := store.NewDocuments(pool)
	original := guardarDocumento(t, docs, "https://ejemplo.org/guia")
	guardarDocumento(t, docs, "https://ejemplo.org/api")
	dup := docPrueba("https://espejo.org/guia", "contenido de otra cosa")
	rec, err := docs.Lookup(t.Context(), dup)
	if err != nil {
		t.Fatal(err)
	}
	rec.DuplicateOf = original.ID
	if err := docs.Commit(t.Context(), dup, rec); err != nil {
		t.Fatal(err)
	}

	_, sinDup, _ := docs.List(t.Context(), "", false, 10, 0)
	_, conDup, _ := docs.List(t.Context(), "", true, 10, 0)
	if sinDup != 2 || conDup != 3 {
		t.Errorf("sin duplicados %d, con duplicados %d; quiero 2 y 3", sinDup, conDup)
	}
	originales, duplicados, err := docs.Counts(t.Context())
	if err != nil || originales != 2 || duplicados != 1 {
		t.Errorf("Counts = %d, %d, %v", originales, duplicados, err)
	}
}

func TestLookupNoHaceDuplicadoAUnDocumentoPosterior(t *testing.T) {
	pool := storetest.Pool(t)
	docs := store.NewDocuments(pool)
	// Mismo contenido: "original" se guarda primero y "copia" después.
	original := docPrueba("https://ejemplo.org/a", "contenido igual")
	copia := docPrueba("https://ejemplo.org/b", "contenido igual")
	copia.ContentHash = original.ContentHash
	rec, _ := docs.Lookup(t.Context(), original)
	if err := docs.Commit(t.Context(), original, rec); err != nil {
		t.Fatal(err)
	}
	rec, _ = docs.Lookup(t.Context(), copia)
	if rec.DuplicateOf != original.ID {
		t.Fatalf("la copia debe apuntar al original: %+v", rec)
	}
	if err := docs.Commit(t.Context(), copia, rec); err != nil {
		t.Fatal(err)
	}
	// El original vuelve a rastrearse: no debe quedar apuntando a su propia copia.
	rec, _ = docs.Lookup(t.Context(), original)
	if rec.DuplicateOf != "" {
		t.Errorf("el original no debe ser duplicado de una copia posterior: %+v", rec)
	}
}
