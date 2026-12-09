package routes_test

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/assistant"
	"github.com/onnasoft/atlas/internal/search"
	"github.com/onnasoft/atlas/internal/store"
)

// fixedReranker scores every passage high, so each result gets a suggestion.
type fixedReranker struct{}

func (fixedReranker) Rerank(_ context.Context, _ string, ids, _ []string) (map[string]float64, error) {
	out := map[string]float64{}
	for _, id := range ids {
		out[id] = 0.9
	}
	return out, nil
}

type twoResults struct{}

// neutral returns two results with ordinary text, so the assistant suggests a grade for each.
func neutral() search.Page {
	return search.Page{Hits: []search.Hit{
		{ChunkID: "c1", DocumentID: "d1", URL: "https://a.org/c1", Title: "Notes one", Snippet: "some <mark>text</mark> one"},
		{ChunkID: "c2", DocumentID: "d2", URL: "https://a.org/c2", Title: "Notes two", Snippet: "some text two"},
	}}
}

func (twoResults) LexicalSearch(context.Context, search.Query) (search.Page, error) {
	return neutral(), nil
}
func (twoResults) HybridSearch(context.Context, search.Query) (search.Page, error) {
	return neutral(), nil
}

// TestEvaluateAgainAfterReset: a query marked evaluated, reset and graded again must offer to mark it again.
func TestEvaluateAgainAfterReset(t *testing.T) {
	dsn := os.Getenv("ATLAS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip()
	}
	ctx := context.Background()
	pool, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	cands := store.NewCandidateQueries(pool)
	if _, err := cands.Add(ctx, "m", []assistant.Candidate{{Query: "cache", DocumentIDs: []string{"d1"}}, {Query: "notes sharing", DocumentIDs: []string{"d2"}}}); err != nil {
		t.Fatal(err)
	}
	policy, _ := assistant.NewPolicy("standard", nil)
	judged := store.NewJudgments(pool)
	sugg := store.NewSuggestions(pool)
	grades := &assistant.GradeService{Reranker: fixedReranker{}, ModelName: "m", Search: twoResults{}, Judged: judged, Store: sugg, Policy: policy}
	r := appWithCrawler(t, routes.Deps{Search: twoResults{}, Judgments: judged, Candidates: cands, Grades: grades, Policy: policy})
	cookie, csrf := adminSession(t, r)
	h := map[string]string{"X-CSRF-Token": csrf}

	acceptAll := func(q string) {
		for _, c := range []string{"c1", "c2"} {
			form := url.Values{"query": {q}, "chunk_id": {c}, "document_id": {"d" + c[1:]}, "url": {"https://a.org/" + c}}
			rec := send(r, http.MethodPost, "/admin/relevance/suggestion/accept", form, h, cookie)
			if rec.Code != http.StatusOK {
				t.Fatalf("accept %s %s: %d %s", q, c, rec.Code, rec.Body.String())
			}
		}
	}
	// state checks the evaluate controls: offer to mark, or show the query as evaluated.
	state := func(label, q string, wantMark, wantEvaluated bool) {
		ctl := send(r, http.MethodGet, "/admin/relevance/evaluate-controls?q="+url.QueryEscape(q), nil, nil, cookie).Body.String()
		page := send(r, http.MethodGet, "/admin/relevance?q="+url.QueryEscape(q), nil, nil, cookie).Body.String()
		if !strings.Contains(page, `hx-sync="this:replace"`) {
			t.Errorf("%s: the evaluate controls must replace a refresh that is still in flight", label)
		}
		if strings.Contains(ctl, "Mark as evaluated") != wantMark {
			t.Errorf("%s: mark button = %v, want %v", label, strings.Contains(ctl, "Mark as evaluated"), wantMark)
		}
		if strings.Contains(ctl, ">Evaluated<") != wantEvaluated {
			t.Errorf("%s: evaluated badge = %v, want %v", label, strings.Contains(ctl, ">Evaluated<"), wantEvaluated)
		}
	}
	reset := func(q string) {
		rec := send(r, http.MethodPost, "/admin/relevance/grades/reset", url.Values{"query": {q}}, h, cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("reset %s: %d %s", q, rec.Code, rec.Body.String())
		}
	}
	suggest := func(q string) {
		if _, err := grades.SuggestGrades(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	mark := func(q string, on string) {
		rec := send(r, http.MethodPost, "/admin/relevance/candidate/evaluate", url.Values{"query": {q}, "evaluated": {on}}, h, cookie)
		if rec.Code >= 300 {
			t.Fatalf("evaluate %s: %d %s", q, rec.Code, rec.Body.String())
		}
	}

	// First pass on "cache": suggest, approve all, mark as evaluated.
	suggest("cache")
	acceptAll("cache")
	state("first pass, all graded", "cache", true, false)
	mark("cache", "1")
	state("first pass, marked", "cache", false, true)

	// Second pass on "cache", after a reset: suggest and approve all again.
	reset("cache")
	state("second pass, after reset", "cache", false, false)
	suggest("cache")
	acceptAll("cache")
	state("second pass, all graded again", "cache", true, false)

	// Flow 1 on "notes sharing", then flow 2 on "notes sharing" (reset after marking).
	suggest("notes sharing")
	acceptAll("notes sharing")
	state("other query, all graded", "notes sharing", true, false)
	mark("notes sharing", "1")
	reset("notes sharing")
	suggest("notes sharing")
	acceptAll("notes sharing")
	state("other query, second pass", "notes sharing", true, false)
}
