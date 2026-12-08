// Package storagetest provides an in-memory fake of the atlas-storage HTTP service for tests.
//
// The fake keeps documents between requests, so it can check behaviour that depends on state (a document
// that was deleted is no longer found). It only implements the document endpoints; search is not simulated.
package storagetest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/storage"
)

// Server starts a fake atlas-storage that requires the Bearer token. Its documents are identified by
// document.IDFor(url), the same identity Atlas uses, and it starts empty. The server closes when the test ends.
func Server(t testing.TB, token string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	docs := map[string]storage.Document{}

	authorized := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return false
		}
		return true
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})
	mux.HandleFunc("PUT /v1/documents", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		var in storage.DocumentInput
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.URL == "" {
			http.Error(w, `{"error":"invalid JSON or missing url"}`, http.StatusBadRequest)
			return
		}
		now := time.Now().UTC()
		id := document.IDFor(in.URL)
		mu.Lock()
		prev, existed := docs[id]
		doc := storage.Document{ID: id, URL: in.URL, Title: in.Title, Content: in.Content, Metadata: in.Metadata, UpdatedAt: now}
		if existed {
			doc.CreatedAt = prev.CreatedAt
		} else {
			doc.CreatedAt = now
		}
		docs[id] = doc
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(storage.PutResult{ID: id, URL: in.URL, Title: in.Title, UpdatedAt: now})
	})
	mux.HandleFunc("GET /v1/documents/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		mu.Lock()
		doc, ok := docs[r.PathValue("id")]
		mu.Unlock()
		if !ok {
			http.Error(w, `{"error":"document not found"}`, http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(doc)
	})
	mux.HandleFunc("DELETE /v1/documents/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		id := r.PathValue("id")
		mu.Lock()
		_, ok := docs[id]
		delete(docs, id)
		mu.Unlock()
		if !ok {
			http.Error(w, `{"error":"document not found"}`, http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}
