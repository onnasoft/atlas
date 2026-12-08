package contract

import (
	"testing"

	"github.com/onnasoft/atlas/internal/document"
)

// Sink runs the conformance tests for document.Sink. newSink must return a sink with no stored documents
// on every call. A Sink has no read operations, so these tests check the outcome of each call: Put and
// Delete succeed and repeat without error. The stored content is checked by the StorageProvider suite.
func Sink(t *testing.T, newSink func(t testing.TB) document.Sink) {
	doc := func(content string) document.Document {
		return document.Document{
			ID:           document.IDFor("https://contract.test/sink"),
			URL:          "https://contract.test/sink",
			CanonicalURL: "https://contract.test/sink",
			Title:        "Test",
			Content:      content,
			Source:       "html",
			ContentHash:  contentHash(content),
		}
	}

	t.Run("Put repeated with the same document is not an error", func(t *testing.T) {
		s := newSink(t)
		ctx := t.Context()
		for i := 0; i < 2; i++ {
			if err := s.Put(ctx, doc("body")); err != nil {
				t.Fatalf("Put %d: %v", i, err)
			}
		}
	})

	t.Run("Put with changed content is not an error", func(t *testing.T) {
		s := newSink(t)
		ctx := t.Context()
		if err := s.Put(ctx, doc("first")); err != nil {
			t.Fatal(err)
		}
		if err := s.Put(ctx, doc("second")); err != nil {
			t.Errorf("Put of changed content: %v", err)
		}
	})

	t.Run("Delete repeated is not an error", func(t *testing.T) {
		s := newSink(t)
		ctx := t.Context()
		d := doc("body")
		if err := s.Put(ctx, d); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if err := s.Delete(ctx, d.ID); err != nil {
				t.Fatalf("Delete %d: %v", i, err)
			}
		}
	})

	t.Run("Delete of a document never stored is not an error", func(t *testing.T) {
		s := newSink(t)
		if err := s.Delete(t.Context(), "never-stored"); err != nil {
			t.Errorf("Delete: %v", err)
		}
	})

	t.Run("Put after Delete stores the document again", func(t *testing.T) {
		s := newSink(t)
		ctx := t.Context()
		d := doc("body")
		if err := s.Put(ctx, d); err != nil {
			t.Fatal(err)
		}
		if err := s.Delete(ctx, d.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.Put(ctx, d); err != nil {
			t.Errorf("Put after Delete: %v", err)
		}
	})
}
