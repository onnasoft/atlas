package storage

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRerankSendsPassagesAndReadsScores(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/rerank" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			Query    string `json:"query"`
			Passages []struct {
				ID   string `json:"id"`
				Text string `json:"text"`
			} `json:"passages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Query != "cache" || len(body.Passages) != 2 || body.Passages[1].ID != "c2" || body.Passages[1].Text != "b" {
			t.Errorf("body = %+v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"scores": []map[string]any{
			{"id": "c2", "score": 0.9}, {"id": "c1", "score": 0.1},
		}})
	}))
	defer srv.Close()

	c := New(srv.URL, "token")
	scores, err := c.Rerank(context.Background(), "cache", []string{"c1", "c2"}, []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if scores["c2"] != 0.9 || scores["c1"] != 0.1 {
		t.Errorf("scores = %v", scores)
	}
	if _, err := c.Rerank(context.Background(), "cache", []string{"c1"}, nil); err == nil {
		t.Error("ids and texts of different lengths must be an error")
	}
}
