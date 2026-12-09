package assistant

import (
	"context"
	"strings"
	"testing"

	"github.com/onnasoft/atlas/internal/relevance"
	"github.com/onnasoft/atlas/internal/search"
)

// recordingModel answers with a fixed JSON and keeps the user messages it received.
type recordingModel struct {
	answer string
	calls  int
	users  []string
}

func (m *recordingModel) Complete(_ context.Context, _, user string) (string, error) {
	m.calls++
	m.users = append(m.users, user)
	return m.answer, nil
}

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
	m.saved = map[string]Suggestion{}
	for _, s := range sugg {
		m.saved[s.ChunkID] = s
	}
	return nil
}

func (m *memorySuggestions) Suggestions(context.Context, string) (map[string]Suggestion, error) {
	return m.saved, nil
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
	model := &recordingModel{answer: `[{"chunk_id": "c1", "grade": 2, "reason": "explains caching"}]`}
	store := &memorySuggestions{}
	svc := &GradeService{
		Model: model, ModelName: "free", Search: fakeSearch{hits},
		Judged: fakeJudged{"c3": 1}, Store: store,
	}
	sum, err := svc.SuggestGrades(context.Background(), "http cache")
	if err != nil {
		t.Fatal(err)
	}
	if sum.Suggested != 1 || sum.ExpertOnly != 1 || sum.Judged != 1 {
		t.Errorf("summary = %+v", sum)
	}
	if model.calls != 1 {
		t.Fatalf("model calls = %d, want 1", model.calls)
	}
	if strings.Contains(model.users[0], "Monthly price") || strings.Contains(model.users[0], "Cache headers") {
		t.Errorf("sensitive or already judged text was sent to the model: %s", model.users[0])
	}
	if got := store.saved["c1"]; got.Grade != 2 || got.Reason != "explains caching" {
		t.Errorf("saved suggestion = %+v", got)
	}
}

func TestSuggestGradesNeverCallsTheModelForSensitiveQueries(t *testing.T) {
	model := &recordingModel{answer: `[]`}
	store := &memorySuggestions{}
	svc := &GradeService{Model: model, Search: fakeSearch{hits}, Judged: fakeJudged{}, Store: store}
	sum, err := svc.SuggestGrades(context.Background(), "medicine dosage for children")
	if err != nil {
		t.Fatal(err)
	}
	if !sum.QueryExpert || model.calls != 0 || store.saved != nil {
		t.Errorf("summary %+v, calls %d; a sensitive query must get no suggestions", sum, model.calls)
	}
}

func TestParseGradesDropsInvalidEntries(t *testing.T) {
	items := []Item{{ChunkID: "c1"}, {ChunkID: "c2"}}
	got, err := parseGrades(`[
		{"chunk_id": "c1", "grade": 1, "reason": "partly"},
		{"chunk_id": "c1", "grade": 2, "reason": "duplicate"},
		{"chunk_id": "ghost", "grade": 2, "reason": "unknown"},
		{"chunk_id": "c2", "grade": 5, "reason": "out of range"}
	]`, items)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ChunkID != "c1" || got[0].Grade != 1 {
		t.Errorf("got %+v; only the first valid grade for c1 must remain", got)
	}
}

func TestParseGradesFailsWithoutValidGrades(t *testing.T) {
	if _, err := parseGrades(`[{"chunk_id": "ghost", "grade": 2}]`, []Item{{ChunkID: "c1"}}); err == nil {
		t.Error("no valid grades must be an error")
	}
}

func TestSuggestGradesDoesNotProposeRejectedResultsAgain(t *testing.T) {
	model := &recordingModel{answer: `[]`}
	store := &memorySuggestions{saved: map[string]Suggestion{
		"c1": {ChunkID: "c1", Grade: 2, Rejected: true},
	}}
	svc := &GradeService{Model: model, Search: fakeSearch{hits[:1]}, Judged: fakeJudged{}, Store: store}
	if _, err := svc.SuggestGrades(context.Background(), "http cache"); err != nil {
		t.Fatal(err)
	}
	if model.calls != 0 {
		t.Errorf("model calls = %d; a rejected result must not be sent again", model.calls)
	}
}
