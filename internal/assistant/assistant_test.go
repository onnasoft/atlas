package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeModel returns a fixed answer and records what it was asked.
type fakeModel struct {
	answer string
	err    error
	user   string
}

func (f *fakeModel) Complete(_ context.Context, _, user string) (string, error) {
	f.user = user
	return f.answer, f.err
}

var samples = []Sample{
	{ID: "d1", URL: "https://docs.example.org/cache", Title: "HTTP caching", Language: "en", Excerpt: "Caches store responses."},
	{ID: "d2", URL: "https://docs.example.org/es/cache", Title: "Caché HTTP", Language: "es", Excerpt: "La caché guarda respuestas."},
}

func TestProposeKeepsValidCandidates(t *testing.T) {
	m := &fakeModel{answer: `[
		{"query": "http cache", "language": "en", "rationale": "core topic", "document_ids": ["d1", "ghost"]},
		{"query": "HTTP CACHE", "language": "en", "rationale": "duplicate in other case", "document_ids": ["d1"]},
		{"query": "  ", "language": "en", "rationale": "empty", "document_ids": ["d1"]},
		{"query": "sin documento", "language": "es", "rationale": "no valid id", "document_ids": ["ghost"]},
		{"query": "caché del navegador", "language": "es-MX", "rationale": "spanish", "document_ids": ["d2"]}
	]`}
	got, err := Propose(context.Background(), m, samples, 10, "en")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d candidates, want 2: %+v", len(got), got)
	}
	if got[0].Query != "http cache" || len(got[0].DocumentIDs) != 1 || got[0].DocumentIDs[0] != "d1" {
		t.Errorf("first candidate = %+v; unknown ids must be dropped", got[0])
	}
	// The language is the one asked for, whatever the model wrote in its answer.
	if got[1].Language != "en" {
		t.Errorf("language = %q, want the requested en", got[1].Language)
	}
}

// Generating in Spanish asks for Spanish queries and records them as Spanish.
func TestProposeInSpanish(t *testing.T) {
	m := &fakeModel{answer: `[{"query": "caché del navegador", "language": "en", "rationale": "x", "document_ids": ["d2"]}]`}
	got, err := Propose(context.Background(), m, samples, 5, "es")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Language != "es" {
		t.Fatalf("got %+v, want one Spanish query", got)
	}
	if !strings.Contains(m.user, "Spanish") {
		t.Errorf("the prompt must ask for Spanish queries: %s", m.user)
	}
}

func TestProposeRespectsWant(t *testing.T) {
	m := &fakeModel{answer: `[
		{"query": "one", "document_ids": ["d1"]},
		{"query": "two", "document_ids": ["d1"]},
		{"query": "three", "document_ids": ["d1"]}
	]`}
	got, err := Propose(context.Background(), m, samples, 2, "en")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Errorf("got %d candidates, want 2", len(got))
	}
}

func TestProposeToleratesCodeFences(t *testing.T) {
	m := &fakeModel{answer: "Here you go:\n```json\n[{\"query\": \"etag\", \"language\": \"en\", \"document_ids\": [\"d1\"]}]\n```"}
	got, err := Propose(context.Background(), m, samples, 5, "en")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Query != "etag" {
		t.Errorf("got %+v", got)
	}
}

func TestProposeFailsWithoutValidQueries(t *testing.T) {
	tests := map[string]string{
		"no array":     `I cannot do that.`,
		"invalid JSON": `[{"query": }]`,
		"none valid":   `[{"query": "x", "document_ids": ["ghost"]}]`,
	}
	for name, answer := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := Propose(context.Background(), &fakeModel{answer: answer}, samples, 5, "en")
			if err == nil {
				t.Error("want an error")
			}
		})
	}
}

func TestProposeRequiresSamples(t *testing.T) {
	if _, err := Propose(context.Background(), &fakeModel{answer: "[]"}, nil, 5, "en"); err == nil {
		t.Error("no samples must be an error")
	}
}

func TestProposeSendsExcerptsAndIDs(t *testing.T) {
	m := &fakeModel{answer: `[{"query": "x", "document_ids": ["d1"]}]`}
	if _, err := Propose(context.Background(), m, samples, 3, "en"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"id: d1", "https://docs.example.org/cache", "Caches store responses.", "up to 3 queries"} {
		if !strings.Contains(m.user, want) {
			t.Errorf("the prompt misses %q", want)
		}
	}
}

func TestOpenAISendsKeyAndModelAndReadsChoice(t *testing.T) {
	var gotAuth, gotPath string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath = r.Header.Get("Authorization"), r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"hello"}}]}`))
	}))
	t.Cleanup(srv.Close)

	c := NewOpenAI(srv.URL+"/api/v1/", "secret-key", "free-model")
	out, err := c.Complete(context.Background(), "sys", "usr")
	if err != nil {
		t.Fatal(err)
	}
	if out != "hello" {
		t.Errorf("out = %q", out)
	}
	if gotPath != "/api/v1/chat/completions" || gotAuth != "Bearer secret-key" || gotBody["model"] != "free-model" {
		t.Errorf("path %q, auth %q, model %v", gotPath, gotAuth, gotBody["model"])
	}
}

func TestOpenAIErrorsDoNotContainTheKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"invalid api key"}`, http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)

	_, err := NewOpenAI(srv.URL, "secret-key", "m").Complete(context.Background(), "s", "u")
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != http.StatusUnauthorized {
		t.Fatalf("err = %v, want HTTPError 401", err)
	}
	if strings.Contains(err.Error(), "secret-key") {
		t.Errorf("the error exposes the key: %v", err)
	}
}

func TestOpenAIProviderErrorInsideSuccessfulResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
	}))
	t.Cleanup(srv.Close)

	if _, err := NewOpenAI(srv.URL, "k", "m").Complete(context.Background(), "s", "u"); err == nil || !strings.Contains(err.Error(), "rate limited") {
		t.Errorf("err = %v, want the provider's message", err)
	}
}
