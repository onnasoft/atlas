package store_test

import (
	"testing"

	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

func testDoc(url, content string) document.Document {
	id := document.IDFor(url)
	return document.Document{
		ID:           id,
		URL:          url,
		CanonicalURL: url,
		Title:        "t",
		Content:      content,
		ContentHash:  document.ContentHash(content),
		Chunks:       document.Chunks(document.Document{ID: id, Content: content}, 1000),
	}
}

func TestDocumentsVersionesYDuplicados(t *testing.T) {
	ctx := t.Context()
	idx := store.NewDocuments(storetest.Pool(t))

	a := testDoc("https://a.org/x", "content one")
	rec, err := idx.Lookup(ctx, a)
	if err != nil || rec.Version != 1 || !rec.Changed || rec.DuplicateOf != "" {
		t.Fatalf("documento new: %+v, %v", rec, err)
	}
	if err := idx.Commit(ctx, a, rec); err != nil {
		t.Fatal(err)
	}

	// Same content: it does not change, version 1.
	rec, _ = idx.Lookup(ctx, a)
	if rec.Changed || rec.Version != 1 {
		t.Errorf("no changes: %+v", rec)
	}

	// New content: version 2.
	a2 := testDoc("https://a.org/x", "content two")
	rec, _ = idx.Lookup(ctx, a2)
	if !rec.Changed || rec.Version != 2 {
		t.Errorf("cambio de content: %+v", rec)
	}
	// Lookup does not write: the version only advances on commit.
	if again, _ := idx.Lookup(ctx, a2); again.Version != 2 {
		t.Errorf("Lookup must not advance the version: %+v", again)
	}
	if err := idx.Commit(ctx, a2, rec); err != nil {
		t.Fatal(err)
	}

	// Another URL with the same content as the current version: it is a duplicate of the original.
	b := testDoc("https://b.org/copy", "content two")
	rec, err = idx.Lookup(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	if rec.DuplicateOf != a2.ID {
		t.Errorf("duplicate of %q, want %q", rec.DuplicateOf, a2.ID)
	}
}

func TestDocumentsCommitEsIdempotente(t *testing.T) {
	ctx := t.Context()
	idx := store.NewDocuments(storetest.Pool(t))
	d := testDoc("https://c.org/", "texto")
	rec, _ := idx.Lookup(ctx, d)
	for i := 0; i < 2; i++ {
		if err := idx.Commit(ctx, d, rec); err != nil {
			t.Fatal(err)
		}
	}
	if again, _ := idx.Lookup(ctx, d); again.Version != 1 || again.Changed {
		t.Errorf("tras confirmar two veces: %+v", again)
	}
}

func TestDocumentsFindYRemove(t *testing.T) {
	ctx := t.Context()
	pool := storetest.Pool(t)
	idx := store.NewDocuments(pool)
	a := testDoc("https://f.org/x", "content de x")
	b := testDoc("https://f.org/y", "content de x")
	recA, _ := idx.Lookup(ctx, a)
	if err := idx.Commit(ctx, a, recA); err != nil {
		t.Fatal(err)
	}
	// b repeats the content of a: it is recorded as a duplicate.
	recB, _ := idx.Lookup(ctx, b)
	if recB.DuplicateOf != a.ID {
		t.Fatalf("b must be a duplicate of a: %+v", recB)
	}
	if err := idx.Commit(ctx, b, recB); err != nil {
		t.Fatal(err)
	}

	ids, err := idx.Find(ctx, "https://f.org/x")
	if err != nil || len(ids) != 1 || ids[0] != a.ID {
		t.Fatalf("Find = %v, %v", ids, err)
	}

	if err := idx.Remove(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if err := idx.Remove(ctx, a.ID); err != nil {
		t.Errorf("Remove must be idempotent: %v", err)
	}
	if ids, _ := idx.Find(ctx, "https://f.org/x"); len(ids) != 0 {
		t.Errorf("tras Remove, Find = %v", ids)
	}

	// b no longer points to a document that does not exist.
	var dup string
	if err := pool.QueryRow(ctx, `SELECT duplicate_of FROM documents WHERE id = $1`, b.ID).Scan(&dup); err != nil {
		t.Fatal(err)
	}
	if dup != "" {
		t.Errorf("duplicate_of of b = %q, want empty", dup)
	}
}
