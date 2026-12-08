package storage

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/search"
)

// server mimics the atlas-storage contract and requires the Bearer token.
func server(t *testing.T, token string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	autorizado := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return false
		}
		return true
	}
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})
	mux.HandleFunc("PUT /v1/documents", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		var in DocumentInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.URL == "" {
			http.Error(w, `{"error":"invalid JSON"}`, http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(PutResult{ID: "abc", URL: in.URL, Title: in.Title})
	})
	mux.HandleFunc("GET /v1/documents/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		if r.PathValue("id") != "abc" {
			http.Error(w, `{"error":"document not found"}`, http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(Document{ID: "abc", URL: "https://a.org/", Content: "hello"})
	})
	mux.HandleFunc("DELETE /v1/documents/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/search", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"id": "abc", "url": "https://a.org/", "score": 0.9}}})
	})
	mux.HandleFunc("POST /v1/search/lexical", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in["query"] == "" {
			http.Error(w, `{"error":"query cannot be empty"}`, http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{{"document_id": "abc", "chunk_id": "c1", "url": "https://a.org/", "title": "A",
				"heading": "H", "ordinal": 0, "snippet": "hello <mark>world</mark>", "score": 2.5}},
			"total": 1, "limit": in["limit"], "offset": 0,
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestClienteFlujoCompleto(t *testing.T) {
	srv := server(t, "secret")
	c := New(srv.URL+"/", "secret") // the trailing slash is normalized
	ctx := context.Background()

	if err := c.Health(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := c.PutDocument(ctx, DocumentInput{URL: "https://a.org/", Title: "A", Content: "hello"})
	if err != nil || res.ID != "abc" {
		t.Fatalf("PutDocument = %+v, %v", res, err)
	}
	doc, err := c.GetDocument(ctx, "abc")
	if err != nil || doc.Content != "hello" {
		t.Fatalf("GetDocument = %+v, %v", doc, err)
	}
	if _, err := c.GetDocument(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetDocument for a missing document: err = %v, want ErrNotFound", err)
	}
	if err := c.DeleteDocument(ctx, "abc"); err != nil {
		t.Errorf("DeleteDocument: %v", err)
	}
	results, err := c.Search(ctx, "algo", 5)
	if err != nil || len(results) != 1 || results[0].Score != 0.9 || results[0].DocumentID != "abc" {
		t.Errorf("Search = %+v, %v", results, err)
	}
	page, err := c.LexicalSearch(ctx, search.Query{Text: "hello", Limit: 5, Source: "html"})
	if err != nil || page.Total != 1 || len(page.Hits) != 1 || page.Hits[0].Snippet != "hello <mark>world</mark>" || page.Hits[0].ChunkID != "c1" {
		t.Errorf("LexicalSearch = %+v, %v", page, err)
	}
	if _, err := c.LexicalSearch(ctx, search.Query{Text: "", Limit: 5}); err == nil {
		t.Error("an empty query must return the service's error")
	}
}

func TestClienteTokenIncorrecto(t *testing.T) {
	srv := server(t, "secret")
	c := New(srv.URL, "other")
	_, err := c.PutDocument(context.Background(), DocumentInput{URL: "https://a.org/", Content: "x"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusUnauthorized {
		t.Errorf("err = %v, want APIError 401", err)
	}
}

func TestClienteSinServicio(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if err := New(url, "x").Health(context.Background()); err == nil {
		t.Error("a service that is down must return an error")
	}
}

func TestClientePutEnviaVersionYFragmentos(t *testing.T) {
	var recibido DocumentInput
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /v1/documents", func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&recibido); err != nil {
			t.Errorf("invalid body: %v", err)
		}
		_, _ = w.Write([]byte(`{"id":"x","url":"u","title":"t","updated_at":"2026-01-01T00:00:00Z"}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	doc := document.Document{
		CanonicalURL: "https://a.org/x", Title: "T", Content: "one two", Source: "html",
		ContentHash: "h", Version: 3, Chunks: []document.Chunk{{ID: "c0", Ordinal: 0, Text: "one two", Hash: "hc"}},
	}
	if err := New(srv.URL, "t").Put(context.Background(), doc); err != nil {
		t.Fatal(err)
	}
	if recibido.Version != 3 || recibido.ContentHash != "h" || len(recibido.Chunks) != 1 || recibido.Chunks[0].ID != "c0" {
		t.Errorf("the service received %+v", recibido)
	}

	// Without chunks it must send an empty list, so the service deletes the previous ones.
	if err := New(srv.URL, "t").Put(context.Background(), document.Document{CanonicalURL: "https://a.org/x"}); err != nil {
		t.Fatal(err)
	}
	var crudo map[string]any
	data, _ := json.Marshal(recibido)
	_ = json.Unmarshal(data, &crudo)
	if _, ok := crudo["chunks"]; !ok {
		t.Errorf("chunks must be present even when empty: %s", data)
	}
}

func TestClienteDeleteSinDocumentoNoEsError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /v1/documents/{id}", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"documento no encontrado"}`, http.StatusNotFound)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	if err := New(srv.URL, "t").Delete(context.Background(), "x"); err != nil {
		t.Errorf("deleting a missing document must be idempotent, not an error: %v", err)
	}
	if err := New(srv.URL, "t").DeleteDocument(context.Background(), "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("DeleteDocument must keep returning ErrNotFound: %v", err)
	}
}

func TestClienteEnviaIdiomoEnDocumentoYBusqueda(t *testing.T) {
	var putBody, searchBody map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /v1/documents", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&putBody)
		_, _ = w.Write([]byte(`{"id":"x","url":"u","title":"t","updated_at":"2026-01-01T00:00:00Z"}`))
	})
	mux.HandleFunc("POST /v1/search/lexical", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&searchBody)
		_, _ = w.Write([]byte(`{"results":[],"total":0,"limit":5,"offset":0}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c := New(srv.URL, "t")

	doc := document.Document{CanonicalURL: "https://a.org/x", Source: "html", Language: "es"}
	if err := c.Put(context.Background(), doc); err != nil {
		t.Fatal(err)
	}
	if putBody["language"] != "es" {
		t.Errorf("language in the document = %v, want es", putBody["language"])
	}
	if _, ok := putBody["metadata"].(map[string]any)["language"]; ok {
		t.Error("the language must no longer also travel in metadata")
	}

	if _, err := c.LexicalSearch(context.Background(), search.Query{Text: "hello", Limit: 5, Language: "en"}); err != nil {
		t.Fatal(err)
	}
	if searchBody["language"] != "en" {
		t.Errorf("language in the search = %v, want en", searchBody["language"])
	}
	searchBody = nil
	if _, err := c.LexicalSearch(context.Background(), search.Query{Text: "hello", Limit: 5}); err != nil {
		t.Fatal(err)
	}
	if _, ok := searchBody["language"]; ok {
		t.Error("without a language the field is not sent")
	}
}

func TestHybridSearchEnviaFiltrosYDecodificaResultados(t *testing.T) {
	var cuerpo map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/search/hybrid", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&cuerpo)
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{
			"document_id": "abc", "chunk_id": "c1", "url": "https://a.org/", "title": "A",
			"heading": "H", "ordinal": 2, "language": "es", "snippet": "hello <mark>world</mark>", "score": 0.9,
		}}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c := New(srv.URL, "secret")
	page, err := c.HybridSearch(context.Background(), search.Query{Text: "world", Limit: 5, Language: "es", Offset: 10})
	if err != nil {
		t.Fatal(err)
	}
	if cuerpo["query"] != "world" || cuerpo["language"] != "es" || cuerpo["limit"] != float64(5) {
		t.Errorf("cuerpo enviado: %+v", cuerpo)
	}
	if _, ok := cuerpo["offset"]; ok {
		t.Errorf("hybrid search does not support offset; it must not be sent: %+v", cuerpo)
	}
	if len(page.Hits) != 1 || page.Hits[0].Language != "es" || page.Hits[0].Ordinal != 2 || page.Total != 1 {
		t.Errorf("page = %+v", page)
	}
}
