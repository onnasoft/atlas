package assistant

import (
	"context"
	"testing"

	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/storage"
)

type fakeLister struct{ docs []document.Summary }

func (f fakeLister) List(_ context.Context, _ document.ListFilter, _, _ int) ([]document.Summary, int, error) {
	return f.docs, len(f.docs), nil
}

type fakeContent struct{ texts map[string]string }

func (f fakeContent) GetDocument(_ context.Context, id string) (storage.Document, error) {
	text, ok := f.texts[id]
	if !ok {
		return storage.Document{}, storage.ErrNotFound
	}
	return storage.Document{ID: id, Content: text}, nil
}

type fakeCandidates struct {
	added int
	model string
}

func (f *fakeCandidates) Add(_ context.Context, model string, cands []Candidate) (int, error) {
	f.model = model
	f.added = len(cands)
	return len(cands), nil
}

func TestSampleRotatesAcrossHosts(t *testing.T) {
	docs := []document.Summary{
		{ID: "a1", URL: "https://a.org/1"},
		{ID: "a2", URL: "https://a.org/2"},
		{ID: "a3", URL: "https://a.org/3"},
		{ID: "b1", URL: "https://b.org/1"},
		{ID: "c1", URL: "https://c.org/1"},
	}
	content := fakeContent{texts: map[string]string{"a1": "x", "a2": "x", "a3": "x", "b1": "x", "c1": "x"}}
	s := &Service{Documents: fakeLister{docs}, Content: content, SampleSize: 3}

	got, err := s.Sample(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// One document from each host before a second one from the first host.
	want := []string{"a1", "b1", "c1"}
	if len(got) != len(want) {
		t.Fatalf("got %d samples, want %d", len(got), len(want))
	}
	for i, id := range want {
		if got[i].ID != id {
			t.Errorf("sample %d = %s, want %s", i, got[i].ID, id)
		}
	}
}

func TestSampleSkipsDocumentsWithoutContent(t *testing.T) {
	docs := []document.Summary{{ID: "gone", URL: "https://a.org/gone"}, {ID: "here", URL: "https://a.org/here"}}
	content := fakeContent{texts: map[string]string{"here": "text"}}
	s := &Service{Documents: fakeLister{docs}, Content: content, SampleSize: 5}

	got, err := s.Sample(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "here" || got[0].Excerpt != "text" {
		t.Errorf("samples = %+v", got)
	}
}

func TestSampleWithoutDocumentsFails(t *testing.T) {
	s := &Service{Documents: fakeLister{}, Content: fakeContent{}, SampleSize: 5}
	if _, err := s.Sample(context.Background()); err == nil {
		t.Error("an empty index must be an error")
	}
}

func TestGenerateSavesOnlyWhenStoreIsSet(t *testing.T) {
	docs := []document.Summary{{ID: "d1", URL: "https://a.org/1", Language: "en"}}
	content := fakeContent{texts: map[string]string{"d1": "caching text"}}
	model := &fakeModel{answer: `[{"query": "http caching", "language": "en", "document_ids": ["d1"]}]`}

	dry := &Service{Model: model, Documents: fakeLister{docs}, Content: content, SampleSize: 5, Queries: 3}
	res, err := dry.Generate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Candidates) != 1 || res.Added != 0 {
		t.Errorf("dry run result = %+v", res)
	}

	store := &fakeCandidates{}
	saving := &Service{Model: model, ModelName: "free-model", Documents: fakeLister{docs}, Content: content,
		Candidates: store, SampleSize: 5, Queries: 3}
	res, err = saving.Generate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 1 || store.added != 1 || store.model != "free-model" {
		t.Errorf("saved result = %+v, store = %+v", res, store)
	}
}

func TestSampleSkipsPlaceholderHosts(t *testing.T) {
	docs := []document.Summary{
		{ID: "ex", URL: "https://example.com/"},
		{ID: "sub", URL: "https://docs.example.org/x"},
		{ID: "real", URL: "https://onnasoft.us/page"},
	}
	content := fakeContent{texts: map[string]string{"ex": "x", "sub": "x", "real": "x"}}
	s := &Service{Documents: fakeLister{docs}, Content: content, SampleSize: 5}

	got, err := s.Sample(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "real" {
		t.Errorf("samples = %+v; only the real site must remain", got)
	}
}

func TestIsPlaceholderHost(t *testing.T) {
	for host, want := range map[string]bool{
		"example.com": true, "www.example.org": true, "example.net:8080": true, "app.test": true,
		"foo.example": true, "onnasoft.us": false, "myexample.com": false, "example.com.mx": false,
	} {
		if got := IsPlaceholderHost(host); got != want {
			t.Errorf("IsPlaceholderHost(%q) = %v, want %v", host, got, want)
		}
	}
}

// byLanguageLister lists only the documents of the language it is asked for.
type byLanguageLister struct{ docs []document.Summary }

func (f byLanguageLister) List(_ context.Context, filter document.ListFilter, _, _ int) ([]document.Summary, int, error) {
	var out []document.Summary
	for _, d := range f.docs {
		if filter.Language == "" || d.Language == filter.Language {
			out = append(out, d)
		}
	}
	return out, len(out), nil
}

// Generate asks once for each language, with samples of that language, so Spanish gets its own queries.
func TestGenerateRunsEachLanguage(t *testing.T) {
	docs := []document.Summary{
		{ID: "e1", URL: "https://docs.acme.org/x", Title: "Cache", Language: "en"},
		{ID: "s1", URL: "https://docs.beta.org/y", Title: "Caché", Language: "es"},
	}
	content := fakeContent{texts: map[string]string{"e1": "English text.", "s1": "Texto en español."}}
	model := &fakeModel{answer: `[{"query": "cache", "language": "en", "rationale": "r", "document_ids": ["e1", "s1"]}]`}
	s := &Service{Model: model, Documents: byLanguageLister{docs}, Content: content, SampleSize: 5, Queries: 3}

	res, err := s.Generate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	langs := map[string]bool{}
	for _, c := range res.Candidates {
		langs[c.Language] = true
	}
	if !langs["en"] || !langs["es"] || len(res.Candidates) != 2 {
		t.Errorf("candidates %+v: each language must get its own queries", res.Candidates)
	}
}
