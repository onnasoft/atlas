package routes_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/assistant"
	"github.com/onnasoft/atlas/internal/search"
)

// fakeGradeSearcher returns one ordinary result and one sensitive result.
type fakeGradeSearcher struct{}

func (fakeGradeSearcher) LexicalSearch(context.Context, search.Query) (search.Page, error) {
	return search.Page{Hits: []search.Hit{
		{ChunkID: "c1", DocumentID: "d1", URL: "https://a.org/cache", Title: "HTTP caching", Snippet: "caches <mark>store</mark> responses"},
		{ChunkID: "c2", DocumentID: "d2", URL: "https://a.org/price", Title: "Pricing plans", Snippet: "monthly price"},
	}}, nil
}

func (f fakeGradeSearcher) HybridSearch(ctx context.Context, q search.Query) (search.Page, error) {
	return f.LexicalSearch(ctx, q)
}

// fakeGrades keeps suggestions in memory and records whether it was asked to suggest.
type fakeGrades struct {
	suggested bool
	saved     map[string]assistant.Suggestion
}

func (f *fakeGrades) SuggestGrades(context.Context, string) (assistant.GradeSummary, error) {
	f.suggested = true
	return assistant.GradeSummary{Suggested: 1}, nil
}

func (f *fakeGrades) Suggestions(context.Context, string) (map[string]assistant.Suggestion, error) {
	return f.saved, nil
}

func TestRelevancePageShowsSuggestionsAndExpertOnlyResults(t *testing.T) {
	grades := &fakeGrades{saved: map[string]assistant.Suggestion{
		"c1": {ChunkID: "c1", Grade: 2, Reason: "explains caching"},
	}}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: &fakeJudgments{}, Grades: grades})
	cookie, _ := adminSession(t, r)

	rec := send(r, http.MethodGet, "/admin/relevance?q=cache", nil, nil, cookie)
	body := rec.Body.String()
	if !strings.Contains(body, "AI suggests grade 2") || !strings.Contains(body, "explains caching") {
		t.Errorf("the suggestion must be shown: %s", body)
	}
	if !strings.Contains(body, "Expert review required") {
		t.Errorf("a sensitive result must be marked for expert review: %s", body)
	}
	if !strings.Contains(body, "Suggest grades") {
		t.Errorf("the suggest-grades button must be shown: %s", body)
	}
	if strings.Count(body, "AI suggests grade") != 1 {
		t.Errorf("only one result has a suggestion; the sensitive one must have none")
	}
}

func TestRelevanceSuggestGradesRequiresCSRFAndConfiguration(t *testing.T) {
	grades := &fakeGrades{}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: &fakeJudgments{}, Grades: grades})
	cookie, csrf := adminSession(t, r)

	form := url.Values{"query": {"cache"}}
	rec := send(r, http.MethodPost, "/admin/relevance/grades", form, nil, cookie)
	if rec.Code != http.StatusForbidden || grades.suggested {
		t.Errorf("without CSRF: status %d, suggested %v", rec.Code, grades.suggested)
	}
	rec = send(r, http.MethodPost, "/admin/relevance/grades", form, map[string]string{"X-CSRF-Token": csrf}, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `id="job-grades"`) {
		t.Fatalf("status %d: the reply must be the job panel: %s", rec.Code, rec.Body.String())
	}
	done := waitJob(t, r, cookie, "/admin/relevance/jobs/grades?q=cache")
	if !grades.suggested || !strings.Contains(done.Body.String(), "suggestion(s) added") || done.Header().Get("HX-Refresh") != "true" {
		t.Errorf("suggested %v, refresh %q: %s", grades.suggested, done.Header().Get("HX-Refresh"), done.Body.String())
	}

	r = appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: &fakeJudgments{}})
	cookie, csrf = adminSession(t, r)
	rec = send(r, http.MethodPost, "/admin/relevance/grades", form, map[string]string{"X-CSRF-Token": csrf}, cookie)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("not configured: status %d, want 503", rec.Code)
	}
}

func TestRelevanceSuggestGradesShowsErrors(t *testing.T) {
	failing := &failingGrades{}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: &fakeJudgments{}, Grades: failing})
	cookie, csrf := adminSession(t, r)
	send(r, http.MethodPost, "/admin/relevance/grades", url.Values{"query": {"cache"}}, map[string]string{"X-CSRF-Token": csrf}, cookie)
	done := waitJob(t, r, cookie, "/admin/relevance/jobs/grades?q=cache")
	if !strings.Contains(done.Body.String(), "provider down") || !strings.Contains(done.Body.String(), "text-red-700") {
		t.Errorf("the error must be shown on the panel: %s", done.Body.String())
	}
}

type failingGrades struct{}

func (failingGrades) SuggestGrades(context.Context, string) (assistant.GradeSummary, error) {
	return assistant.GradeSummary{}, errors.New("provider down")
}

func (failingGrades) Suggestions(context.Context, string) (map[string]assistant.Suggestion, error) {
	return nil, nil
}

// waitJob polls a job's status until it stops running, the way the page does, and returns the last reply.
func waitJob(t *testing.T, r *gin.Engine, cookie *http.Cookie, path string) *httptest.ResponseRecorder {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		rec := send(r, http.MethodGet, path, nil, nil, cookie)
		if !strings.Contains(rec.Body.String(), `hx-trigger="every 2s"`) || time.Now().After(deadline) {
			return rec
		}
		time.Sleep(5 * time.Millisecond)
	}
}
