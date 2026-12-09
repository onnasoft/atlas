package storage

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/onnasoft/atlas/internal/search"
)

func TestChunksReturnsTheTextOfEverySection(t *testing.T) {
	doc := "a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/documents/"+doc+"/chunks" {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "documento no encontrado"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"document_id": doc, "chunks": []map[string]any{
			{"id": "c1", "text": "## Intro\n\nfirst"},
			{"id": "c2", "text": "## Cache-Control\n\nSet max-age."},
		}})
	}))
	defer srv.Close()

	c := New(srv.URL, "token")
	texts, err := c.Chunks(context.Background(), doc)
	if err != nil || texts["c2"] != "## Cache-Control\n\nSet max-age." || len(texts) != 2 {
		t.Errorf("texts %v err %v", texts, err)
	}
	none, err := c.Chunks(context.Background(), "0000000000000000000000000000000000000000000000000000000000000000")
	if err != nil || len(none) != 0 {
		t.Errorf("an unknown document has no sections: %v, err %v", none, err)
	}
}

func TestHybridSearchReadsTheDocumentId(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{
			{"id": "doc1", "chunk_id": "c1", "title": "T", "url": "https://a.org", "snippet": "s", "score": 0.5},
		}})
	}))
	defer srv.Close()
	page, err := New(srv.URL, "token").HybridSearch(context.Background(), search.Query{Text: "q", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Hits) != 1 || page.Hits[0].DocumentID != "doc1" || page.Hits[0].ChunkID != "c1" {
		t.Errorf("hits = %+v; the hybrid document id must become DocumentID", page.Hits)
	}
}
