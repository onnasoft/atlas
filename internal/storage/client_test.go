package storage

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// servidor imita el contrato de atlas-storage y exige el token Bearer.
func servidor(t *testing.T, token string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	autorizado := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, `{"error":"no autorizado"}`, http.StatusUnauthorized)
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
			http.Error(w, `{"error":"JSON inválido"}`, http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(PutResult{ID: "abc", URL: in.URL, Title: in.Title})
	})
	mux.HandleFunc("GET /v1/documents/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !autorizado(w, r) {
			return
		}
		if r.PathValue("id") != "abc" {
			http.Error(w, `{"error":"documento no encontrado"}`, http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(Document{ID: "abc", URL: "https://a.org/", Content: "hola"})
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
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []SearchResult{{ID: "abc", URL: "https://a.org/", Score: 0.9}}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestClienteFlujoCompleto(t *testing.T) {
	srv := servidor(t, "secreto")
	c := New(srv.URL+"/", "secreto") // la barra final se normaliza
	ctx := context.Background()

	if err := c.Health(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := c.PutDocument(ctx, DocumentInput{URL: "https://a.org/", Title: "A", Content: "hola"})
	if err != nil || res.ID != "abc" {
		t.Fatalf("PutDocument = %+v, %v", res, err)
	}
	doc, err := c.GetDocument(ctx, "abc")
	if err != nil || doc.Content != "hola" {
		t.Fatalf("GetDocument = %+v, %v", doc, err)
	}
	if _, err := c.GetDocument(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetDocument inexistente: err = %v, quiero ErrNotFound", err)
	}
	if err := c.DeleteDocument(ctx, "abc"); err != nil {
		t.Errorf("DeleteDocument: %v", err)
	}
	results, err := c.Search(ctx, "algo", 5)
	if err != nil || len(results) != 1 || results[0].Score != 0.9 {
		t.Errorf("Search = %+v, %v", results, err)
	}
}

func TestClienteTokenIncorrecto(t *testing.T) {
	srv := servidor(t, "secreto")
	c := New(srv.URL, "otro")
	_, err := c.PutDocument(context.Background(), DocumentInput{URL: "https://a.org/", Content: "x"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusUnauthorized {
		t.Errorf("err = %v, quiero APIError 401", err)
	}
}

func TestClienteSinServicio(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if err := New(url, "x").Health(context.Background()); err == nil {
		t.Error("un servicio caído debe dar error")
	}
}
