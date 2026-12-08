package contract

import (
	"errors"
	"testing"

	"github.com/onnasoft/atlas/internal/storage"
)

// StorageProvider runs the conformance tests for the document part of storage.Provider: put, get and
// delete. newProvider must return a provider with no stored documents on every call. Search is not covered
// here: its results depend on the service's text and vector indexes.
func StorageProvider(t *testing.T, newProvider func(t testing.TB) storage.Provider) {
	input := func(url, content string) storage.DocumentInput {
		return storage.DocumentInput{URL: url, Title: "Test", Content: content, Chunks: []storage.ChunkInput{}}
	}

	t.Run("PutDocument returns the same ID for the same URL", func(t *testing.T) {
		p := newProvider(t)
		ctx := t.Context()
		const url = "https://contract.test/identity"
		first, err := p.PutDocument(ctx, input(url, "one"))
		if err != nil {
			t.Fatal(err)
		}
		second, err := p.PutDocument(ctx, input(url, "two"))
		if err != nil {
			t.Fatal(err)
		}
		if first.ID == "" || first.ID != second.ID {
			t.Errorf("IDs %q and %q; want the same non-empty ID for the same URL", first.ID, second.ID)
		}
	})

	t.Run("different URLs get different IDs", func(t *testing.T) {
		p := newProvider(t)
		ctx := t.Context()
		a, err := p.PutDocument(ctx, input("https://contract.test/a", "a"))
		if err != nil {
			t.Fatal(err)
		}
		b, err := p.PutDocument(ctx, input("https://contract.test/b", "b"))
		if err != nil {
			t.Fatal(err)
		}
		if a.ID == b.ID {
			t.Errorf("both URLs got ID %q", a.ID)
		}
	})

	t.Run("GetDocument returns the content of the last put", func(t *testing.T) {
		p := newProvider(t)
		ctx := t.Context()
		const url = "https://contract.test/content"
		if _, err := p.PutDocument(ctx, input(url, "first version")); err != nil {
			t.Fatal(err)
		}
		res, err := p.PutDocument(ctx, input(url, "second version"))
		if err != nil {
			t.Fatal(err)
		}
		doc, err := p.GetDocument(ctx, res.ID)
		if err != nil {
			t.Fatal(err)
		}
		if doc.Content != "second version" || doc.URL != url {
			t.Errorf("GetDocument = content %q, url %q; want %q, %q", doc.Content, doc.URL, "second version", url)
		}
	})

	t.Run("GetDocument of an unknown ID returns ErrNotFound", func(t *testing.T) {
		p := newProvider(t)
		if _, err := p.GetDocument(t.Context(), "no-such-id"); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("err = %v; want storage.ErrNotFound", err)
		}
	})

	t.Run("DeleteDocument removes the document", func(t *testing.T) {
		p := newProvider(t)
		ctx := t.Context()
		res, err := p.PutDocument(ctx, input("https://contract.test/delete", "bye"))
		if err != nil {
			t.Fatal(err)
		}
		if err := p.DeleteDocument(ctx, res.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := p.GetDocument(ctx, res.ID); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("after delete, GetDocument err = %v; want storage.ErrNotFound", err)
		}
	})

	t.Run("DeleteDocument of an unknown ID returns ErrNotFound", func(t *testing.T) {
		p := newProvider(t)
		if err := p.DeleteDocument(t.Context(), "no-such-id"); !errors.Is(err, storage.ErrNotFound) {
			t.Errorf("err = %v; want storage.ErrNotFound", err)
		}
	})
}
