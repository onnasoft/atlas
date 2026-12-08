package contract

import (
	"testing"

	"github.com/onnasoft/atlas/internal/document"
)

// DocumentIndex runs the conformance tests for document.Index. newIndex must return an empty index on
// every call.
func DocumentIndex(t *testing.T, newIndex func(t testing.TB) document.Index) {
	doc := func(url, content string) document.Document {
		return document.Document{
			ID:           document.IDFor(url),
			URL:          url,
			CanonicalURL: url,
			Title:        "Test",
			ContentHash:  contentHash(content),
		}
	}

	t.Run("Lookup of a new document does not write", func(t *testing.T) {
		idx := newIndex(t)
		ctx := t.Context()
		d := doc("https://contract.test/new", "one")
		for i := 0; i < 2; i++ {
			rec, err := idx.Lookup(ctx, d)
			if err != nil {
				t.Fatal(err)
			}
			if rec.Version != 1 || !rec.Changed || rec.DuplicateOf != "" {
				t.Errorf("Lookup %d = %+v; want Version 1, Changed true, no duplicate", i, rec)
			}
		}
	})

	t.Run("the same committed hash does not change; a new hash bumps the version", func(t *testing.T) {
		idx := newIndex(t)
		ctx := t.Context()
		d := doc("https://contract.test/versions", "original")
		rec, _ := idx.Lookup(ctx, d)
		if err := idx.Commit(ctx, d, rec); err != nil {
			t.Fatal(err)
		}
		if again, _ := idx.Lookup(ctx, d); again.Version != 1 || again.Changed {
			t.Errorf("same hash = %+v; want Version 1, Changed false", again)
		}
		changed := doc("https://contract.test/versions", "changed")
		if next, _ := idx.Lookup(ctx, changed); next.Version != 2 || !next.Changed {
			t.Errorf("different hash = %+v; want Version 2, Changed true", next)
		}
	})

	t.Run("Commit is idempotent", func(t *testing.T) {
		idx := newIndex(t)
		ctx := t.Context()
		d := doc("https://contract.test/idem", "x")
		rec, _ := idx.Lookup(ctx, d)
		for i := 0; i < 2; i++ {
			if err := idx.Commit(ctx, d, rec); err != nil {
				t.Fatalf("Commit %d: %v", i, err)
			}
		}
		ids, err := idx.Find(ctx, d.URL)
		if err != nil || len(ids) != 1 {
			t.Errorf("after two identical Commits: %v, %v; want a single document", ids, err)
		}
	})

	t.Run("a duplicate points to the original, and the original does not point to itself", func(t *testing.T) {
		idx := newIndex(t)
		ctx := t.Context()
		original := doc("https://contract.test/original", "same text")
		rec, _ := idx.Lookup(ctx, original)
		if err := idx.Commit(ctx, original, rec); err != nil {
			t.Fatal(err)
		}
		duplicate := doc("https://contract.test/copy", "same text")
		dup, err := idx.Lookup(ctx, duplicate)
		if err != nil {
			t.Fatal(err)
		}
		if dup.DuplicateOf != original.ID {
			t.Errorf("the copy must point to the original: DuplicateOf=%q, want %q", dup.DuplicateOf, original.ID)
		}
		self, _ := idx.Lookup(ctx, original)
		if self.DuplicateOf != "" {
			t.Errorf("the original must not point to itself: %+v", self)
		}
	})

	t.Run("Find returns the documents for that URL and empty when there are none", func(t *testing.T) {
		idx := newIndex(t)
		ctx := t.Context()
		d := doc("https://contract.test/find", "f")
		rec, _ := idx.Lookup(ctx, d)
		if err := idx.Commit(ctx, d, rec); err != nil {
			t.Fatal(err)
		}
		if ids, _ := idx.Find(ctx, d.URL); len(ids) != 1 || ids[0] != d.ID {
			t.Errorf("Find = %v; want [%s]", ids, d.ID)
		}
		if ids, err := idx.Find(ctx, "https://contract.test/none"); err != nil || len(ids) != 0 {
			t.Errorf("Find for a URL without documents = %v, %v", ids, err)
		}
	})

	t.Run("Remove is idempotent and releases the duplicates", func(t *testing.T) {
		idx := newIndex(t)
		ctx := t.Context()
		original := doc("https://contract.test/removable", "removable")
		rec, _ := idx.Lookup(ctx, original)
		if err := idx.Commit(ctx, original, rec); err != nil {
			t.Fatal(err)
		}
		duplicate := doc("https://contract.test/removable-copy", "removable")
		dupRec, _ := idx.Lookup(ctx, duplicate)
		if err := idx.Commit(ctx, duplicate, dupRec); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if err := idx.Remove(ctx, original.ID); err != nil {
				t.Fatalf("Remove %d: %v", i, err)
			}
		}
		if ids, _ := idx.Find(ctx, original.URL); len(ids) != 0 {
			t.Errorf("the removed document is still in the index: %v", ids)
		}
		if after, _ := idx.Lookup(ctx, duplicate); after.DuplicateOf != "" {
			t.Errorf("the copy must stop pointing to the removed document: DuplicateOf=%q", after.DuplicateOf)
		}
	})
}

// contentHash uses the same function as the crawler for the content hash.
func contentHash(text string) string {
	return document.ContentHash(text)
}
