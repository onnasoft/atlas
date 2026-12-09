package storage

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSectionReturnsTheChunkWithItsHeading(t *testing.T) {
	doc := "a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/documents/"+doc+"/chunks" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"document_id": doc, "chunks": []map[string]any{
			{"id": "c1", "heading": "Intro", "text": "first"},
			{"id": "c2", "heading": "Cache-Control", "text": "Set max-age."},
		}})
	}))
	defer srv.Close()

	c := New(srv.URL, "token")
	text, found, err := c.Section(context.Background(), doc, "c2")
	if err != nil || !found || text != "Cache-Control\n\nSet max-age." {
		t.Errorf("text %q found %v err %v", text, found, err)
	}
	if _, found, err := c.Section(context.Background(), doc, "missing"); err != nil || found {
		t.Errorf("an unknown section must not be found: found %v err %v", found, err)
	}
	if _, found, err := c.Section(context.Background(), "0000000000000000000000000000000000000000000000000000000000000000", "c1"); err != nil || found {
		t.Errorf("an unknown document must not be found: found %v err %v", found, err)
	}
}
