package assistant

import (
	"context"
	"strings"
	"testing"

	"github.com/onnasoft/atlas/internal/relevance"
	"github.com/onnasoft/atlas/internal/search"
)

// fakeReranker returns fixed scores and records the ids it was asked to score.
type fakeReranker struct {
	scores map[string]float64
	asked  [][]string
}

func (f *fakeReranker) Rerank(_ context.Context, _ string, ids, _ []string) (map[string]float64, error) {
	f.asked = append(f.asked, ids)
	out := map[string]float64{}
	for _, id := range ids {
		if s, ok := f.scores[id]; ok {
			out[id] = s
		}
	}
	return out, nil
}

func (f *fakeReranker) calls() int { return len(f.asked) }

type fakeSearch struct{ hits []search.Hit }

func (f fakeSearch) LexicalSearch(context.Context, search.Query) (search.Page, error) {
	return search.Page{Hits: f.hits}, nil
}

func (f fakeSearch) HybridSearch(context.Context, search.Query) (search.Page, error) {
	return search.Page{Hits: f.hits}, nil
}

type fakeJudged map[string]relevance.Grade

func (f fakeJudged) ForQuery(context.Context, string) (map[string]relevance.Grade, error) {
	return f, nil
}

type memorySuggestions struct {
	saved map[string]Suggestion
}

func (m *memorySuggestions) SaveSuggestions(_ context.Context, _, _ string, sugg []Suggestion) error {
	if m.saved == nil {
		m.saved = map[string]Suggestion{}
	}
	for _, s := range sugg {
		m.saved[s.ChunkID] = s
	}
	return nil
}

func (m *memorySuggestions) Suggestions(context.Context, string) (map[string]Suggestion, error) {
	return m.saved, nil
}

func (m *memorySuggestions) ClearQuery(context.Context, string) error {
	m.saved = nil
	return nil
}

func (m *memorySuggestions) Reject(_ context.Context, _, chunkID string) error {
	if s, ok := m.saved[chunkID]; ok {
		s.Rejected = true
		m.saved[chunkID] = s
	}
	return nil
}

var hits = []search.Hit{
	{ChunkID: "c1", URL: "https://a.org/cache", Title: "HTTP caching", Snippet: "Caches store <mark>responses</mark>."},
	{ChunkID: "c2", URL: "https://a.org/price", Title: "Pricing plans", Snippet: "Monthly price of the plan."},
	{ChunkID: "c3", URL: "https://a.org/done", Title: "Already judged", Snippet: "Cache headers."},
}

func TestSuggestGradesSkipsSensitiveAndJudgedResults(t *testing.T) {
	rr := &fakeReranker{scores: map[string]float64{"c1": 0.9}}
	store := &memorySuggestions{}
	svc := &GradeService{
		Reranker: rr, ModelName: "bge-reranker-base", Search: fakeSearch{hits},
		Judged: fakeJudged{"c3": 1}, Store: store,
	}
	sum, err := svc.SuggestGrades(context.Background(), "http cache")
	if err != nil {
		t.Fatal(err)
	}
	if sum.Suggested != 1 || sum.ExpertOnly != 1 || sum.Judged != 1 {
		t.Errorf("summary = %+v", sum)
	}
	if rr.calls() != 1 || len(rr.asked[0]) != 1 || rr.asked[0][0] != "c1" {
		t.Errorf("the reranker must score only c1, got %v", rr.asked)
	}
	got := store.saved["c1"]
	if got.Grade != 2 || !strings.Contains(got.Reason, "0.90") {
		t.Errorf("saved suggestion = %+v", got)
	}
}

func TestSuggestGradesNeverScoresSensitiveQueries(t *testing.T) {
	rr := &fakeReranker{}
	store := &memorySuggestions{}
	svc := &GradeService{Reranker: rr, Search: fakeSearch{hits}, Judged: fakeJudged{}, Store: store}
	sum, err := svc.SuggestGrades(context.Background(), "medicine dosage for children")
	if err != nil {
		t.Fatal(err)
	}
	if !sum.QueryExpert || rr.calls() != 0 || store.saved != nil {
		t.Errorf("summary %+v, calls %d; a sensitive query must get no suggestions", sum, rr.calls())
	}
}

func TestSuggestGradesDoesNotScoreRejectedResultsAgain(t *testing.T) {
	rr := &fakeReranker{}
	store := &memorySuggestions{saved: map[string]Suggestion{"c1": {ChunkID: "c1", Grade: 2, Rejected: true}}}
	svc := &GradeService{Reranker: rr, Search: fakeSearch{hits[:1]}, Judged: fakeJudged{}, Store: store}
	if _, err := svc.SuggestGrades(context.Background(), "http cache"); err != nil {
		t.Fatal(err)
	}
	if rr.calls() != 0 {
		t.Errorf("reranker calls = %d; a rejected result must not be scored again", rr.calls())
	}
}

func TestGradeFromScoreUsesTheThresholds(t *testing.T) {
	cases := map[float64]int{0.95: 2, 0.72: 2, 0.719: 1, 0.68: 1, 0.679: 0, 0.01: 0}
	for score, want := range cases {
		if got := gradeFromScore(score); got != want {
			t.Errorf("gradeFromScore(%v) = %d, want %d", score, got, want)
		}
	}
}

func TestPassageTextKeepsTheSectionAndStaysWithinTheLimit(t *testing.T) {
	text := passageText(Item{Title: "Caching guide", Heading: "Cache-Control", Snippet: "Set <mark>max-age</mark>."})
	if text != "Caching guide\nCache-Control\nSet max-age." {
		t.Errorf("passage = %q", text)
	}
	long := passageText(Item{Title: "T", Snippet: strings.Repeat("é", 5000)})
	if n := len([]rune(long)); n > maxPassageRunes {
		t.Errorf("passage has %d runes, limit %d", n, maxPassageRunes)
	}
}
