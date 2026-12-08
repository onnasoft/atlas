package store_test

import (
	"testing"

	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

func docPrueba(url, contenido string) document.Document {
	id := document.IDFor(url)
	return document.Document{
		ID:           id,
		URL:          url,
		CanonicalURL: url,
		Title:        "t",
		Content:      contenido,
		ContentHash:  document.ContentHash(contenido),
		Chunks:       document.Chunks(document.Document{ID: id, Content: contenido}, 1000),
	}
}

func TestDocumentsVersionesYDuplicados(t *testing.T) {
	ctx := t.Context()
	idx := store.NewDocuments(storetest.Pool(t))

	a := docPrueba("https://a.org/x", "contenido uno")
	rec, err := idx.Lookup(ctx, a)
	if err != nil || rec.Version != 1 || !rec.Changed || rec.DuplicateOf != "" {
		t.Fatalf("documento nuevo: %+v, %v", rec, err)
	}
	if err := idx.Commit(ctx, a, rec); err != nil {
		t.Fatal(err)
	}

	// Mismo contenido: no cambia, versión 1.
	rec, _ = idx.Lookup(ctx, a)
	if rec.Changed || rec.Version != 1 {
		t.Errorf("sin cambios: %+v", rec)
	}

	// Contenido nuevo: versión 2.
	a2 := docPrueba("https://a.org/x", "contenido dos")
	rec, _ = idx.Lookup(ctx, a2)
	if !rec.Changed || rec.Version != 2 {
		t.Errorf("cambio de contenido: %+v", rec)
	}
	// Lookup no escribe: la versión solo avanza al confirmar.
	if again, _ := idx.Lookup(ctx, a2); again.Version != 2 {
		t.Errorf("Lookup no debe avanzar la versión: %+v", again)
	}
	if err := idx.Commit(ctx, a2, rec); err != nil {
		t.Fatal(err)
	}

	// Otra URL con el mismo contenido que la versión actual: es duplicada del original.
	b := docPrueba("https://b.org/copia", "contenido dos")
	rec, err = idx.Lookup(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if rec.DuplicateOf != a2.ID {
		t.Errorf("duplicado de %q, quiero %q", rec.DuplicateOf, a2.ID)
	}
}

func TestDocumentsCommitEsIdempotente(t *testing.T) {
	ctx := t.Context()
	idx := store.NewDocuments(storetest.Pool(t))
	d := docPrueba("https://c.org/", "texto")
	rec, _ := idx.Lookup(ctx, d)
	for i := 0; i < 2; i++ {
		if err := idx.Commit(ctx, d, rec); err != nil {
			t.Fatal(err)
		}
	}
	if again, _ := idx.Lookup(ctx, d); again.Version != 1 || again.Changed {
		t.Errorf("tras confirmar dos veces: %+v", again)
	}
}
