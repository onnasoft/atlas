package store_test

import (
	"errors"
	"testing"

	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

func saveTestDoc(t *testing.T, docs *store.Documents, url string) document.Document {
	t.Helper()
	doc := testDoc(url, "content de "+url)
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
	saveTestDoc(t, docs, "https://example.org/guide")
	saveTestDoc(t, docs, "https://example.org/api")
	saveTestDoc(t, docs, "https://other.net/100%")

	all, total, err := docs.List(t.Context(), document.ListFilter{Query: "", IncludeDuplicates: false}, 10, 0)
	if err != nil || total != 3 || len(all) != 3 {
		t.Fatalf("no filter: total %d, rows %d, err %v", total, len(all), err)
	}
	page, total, err := docs.List(t.Context(), document.ListFilter{Query: "", IncludeDuplicates: false}, 1, 1)
	if err != nil || total != 3 || len(page) != 1 {
		t.Errorf("second page: total %d, rows %d, err %v", total, len(page), err)
	}

	_, total, _ = docs.List(t.Context(), document.ListFilter{Query: "example.org", IncludeDuplicates: false}, 10, 0)
	if total != 2 {
		t.Errorf("domain filter: total %d, want 2", total)
	}
	// LIKE wildcards are searched literally: "%" only finds the URL that contains it.
	matches, total, _ := docs.List(t.Context(), document.ListFilter{Query: "%", IncludeDuplicates: false}, 10, 0)
	if total != 1 || matches[0].URL != "https://other.net/100%" {
		t.Errorf("'%%' must be literal: total %d, %+v", total, matches)
	}
}

func TestDocumentsGetDevuelveFichaOFaltante(t *testing.T) {
	pool := storetest.Pool(t)
	docs := store.NewDocuments(pool)
	doc := saveTestDoc(t, docs, "https://example.org/guide")

	s, err := docs.Get(t.Context(), doc.ID)
	if err != nil || s.URL != "https://example.org/guide" || s.Version != 1 {
		t.Errorf("Get = %+v, %v", s, err)
	}
	if _, err := docs.Get(t.Context(), "nope"); !errors.Is(err, document.ErrNotFound) {
		t.Errorf("Get inexistente: err = %v", err)
	}
}

func TestDocumentsListOcultaDuplicadosYLosCuenta(t *testing.T) {
	pool := storetest.Pool(t)
	docs := store.NewDocuments(pool)
	original := saveTestDoc(t, docs, "https://example.org/guide")
	saveTestDoc(t, docs, "https://example.org/api")
	dup := testDoc("https://mirror.org/guide", "content of another thing")
	rec, err := docs.Lookup(t.Context(), dup)
	if err != nil {
		t.Fatal(err)
	}
	rec.DuplicateOf = original.ID
	if err := docs.Commit(t.Context(), dup, rec); err != nil {
		t.Fatal(err)
	}

	_, noDup, _ := docs.List(t.Context(), document.ListFilter{Query: "", IncludeDuplicates: false}, 10, 0)
	_, withDup, _ := docs.List(t.Context(), document.ListFilter{Query: "", IncludeDuplicates: true}, 10, 0)
	if noDup != 2 || withDup != 3 {
		t.Errorf("without duplicates %d, with duplicates %d; want 2 and 3", noDup, withDup)
	}
	originales, duplicados, err := docs.Counts(t.Context())
	if err != nil || originales != 2 || duplicados != 1 {
		t.Errorf("Counts = %d, %d, %v", originales, duplicados, err)
	}
}

func TestLookupNoHaceDuplicadoAUnDocumentoPosterior(t *testing.T) {
	pool := storetest.Pool(t)
	docs := store.NewDocuments(pool)
	// Same content: "original" is stored first and "copy" after.
	original := testDoc("https://example.org/a", "same content")
	duplicate := testDoc("https://example.org/b", "same content")
	duplicate.ContentHash = original.ContentHash
	rec, _ := docs.Lookup(t.Context(), original)
	if err := docs.Commit(t.Context(), original, rec); err != nil {
		t.Fatal(err)
	}
	rec, _ = docs.Lookup(t.Context(), duplicate)
	if rec.DuplicateOf != original.ID {
		t.Fatalf("the copy must point to the original: %+v", rec)
	}
	if err := docs.Commit(t.Context(), duplicate, rec); err != nil {
		t.Fatal(err)
	}
	// The original is crawled again: it must not end up pointing to its own copy.
	rec, _ = docs.Lookup(t.Context(), original)
	if rec.DuplicateOf != "" {
		t.Errorf("the original must not be a duplicate of a later copy: %+v", rec)
	}
}

func TestDocumentsListFiltraPorIdiomaYListaIdiomas(t *testing.T) {
	pool := storetest.Pool(t)
	docs := store.NewDocuments(pool)
	save := func(url, lang string) {
		t.Helper()
		doc := testDoc(url, "content de "+url)
		doc.Language = lang
		rec, err := docs.Lookup(t.Context(), doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := docs.Commit(t.Context(), doc, rec); err != nil {
			t.Fatal(err)
		}
	}
	save("https://example.org/es", "es")
	save("https://example.org/en", "en")
	save("https://example.org/none", "")

	_, total, _ := docs.List(t.Context(), document.ListFilter{Language: "es"}, 10, 0)
	if total != 1 {
		t.Errorf("language es: total %d, want 1", total)
	}
	list, _, _ := docs.List(t.Context(), document.ListFilter{Language: "en"}, 10, 0)
	if len(list) != 1 || list[0].Language != "en" {
		t.Errorf("idioma en: %+v", list)
	}
	_, total, _ = docs.List(t.Context(), document.ListFilter{}, 10, 0)
	if total != 3 {
		t.Errorf("no language: total %d, want 3", total)
	}
	languages, err := docs.Languages(t.Context())
	if err != nil || len(languages) != 2 || languages[0] != "en" || languages[1] != "es" {
		t.Errorf("Languages = %v, %v; want [en es]", languages, err)
	}
}
