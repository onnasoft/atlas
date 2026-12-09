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
	"github.com/onnasoft/atlas/internal/relevance"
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

func (f *fakeGrades) Reset(context.Context, string) error {
	f.saved = nil
	return nil
}

func (f *fakeGrades) Reject(_ context.Context, _, chunkID string) error {
	if s, ok := f.saved[chunkID]; ok {
		s.Rejected = true
		f.saved[chunkID] = s
	}
	return nil
}

func TestRelevancePageShowsSuggestionsAndExpertOnlyResults(t *testing.T) {
	grades := &fakeGrades{saved: map[string]assistant.Suggestion{
		"c1": {ChunkID: "c1", Grade: 2, Reason: "explains caching"},
	}}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: &fakeJudgments{}, Grades: grades})
	cookie, _ := adminSession(t, r)

	rec := send(r, http.MethodGet, "/admin/relevance?q=cache", nil, nil, cookie)
	body := rec.Body.String()
	if !strings.Contains(body, "AI suggests: Highly relevant") || !strings.Contains(body, "explains caching") {
		t.Errorf("the suggestion must be shown: %s", body)
	}
	if !strings.Contains(body, "Expert review required") {
		t.Errorf("a sensitive result must be marked for expert review: %s", body)
	}
	if !strings.Contains(body, "Suggest grades") {
		t.Errorf("the suggest-grades button must be shown: %s", body)
	}
	if strings.Count(body, "AI suggests:") != 1 {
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

func (failingGrades) Reset(context.Context, string) error {
	return errors.New("provider down")
}

func (failingGrades) Reject(context.Context, string, string) error {
	return errors.New("provider down")
}

func suggestionForm(query, chunk string) url.Values {
	return url.Values{"query": {query}, "chunk_id": {chunk}, "document_id": {"d1"}, "url": {"https://a.org/cache"}}
}

func TestAcceptSuggestionRecordsTheStoredGradeAsJudgment(t *testing.T) {
	grades := &fakeGrades{saved: map[string]assistant.Suggestion{"c1": {ChunkID: "c1", Grade: 2, Reason: "explains caching"}}}
	judgments := &fakeJudgments{}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: judgments, Grades: grades})
	cookie, csrf := adminSession(t, r)

	// The form tries to send grade 0; the stored suggestion (2) must win.
	form := suggestionForm("cache", "c1")
	form.Set("grade", "0")
	rec := send(r, http.MethodPost, "/admin/relevance/suggestion/accept", form, map[string]string{"X-CSRF-Token": csrf}, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if got := judgments.grades["cache"]["c1"]; got != 2 {
		t.Errorf("saved grade = %v, want the suggested 2", got)
	}
	if strings.Contains(rec.Body.String(), "AI suggests") {
		t.Error("after accepting, the suggestion must no longer be shown")
	}
}

func TestAcceptWithoutSuggestionIsRefused(t *testing.T) {
	judgments := &fakeJudgments{}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: judgments, Grades: &fakeGrades{}})
	cookie, csrf := adminSession(t, r)
	rec := send(r, http.MethodPost, "/admin/relevance/suggestion/accept", suggestionForm("cache", "c1"), map[string]string{"X-CSRF-Token": csrf}, cookie)
	if rec.Code != http.StatusConflict || len(judgments.grades) != 0 {
		t.Errorf("status %d, judgments %v; want 409 and no judgment", rec.Code, judgments.grades)
	}
}

func TestRejectSuggestionHidesItAndKeepsTheResultUnjudged(t *testing.T) {
	grades := &fakeGrades{saved: map[string]assistant.Suggestion{"c1": {ChunkID: "c1", Grade: 2, Reason: "explains caching"}}}
	judgments := &fakeJudgments{}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: judgments, Grades: grades})
	cookie, csrf := adminSession(t, r)

	rec := send(r, http.MethodPost, "/admin/relevance/suggestion/reject", suggestionForm("cache", "c1"), map[string]string{"X-CSRF-Token": csrf}, cookie)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "AI suggests") {
		t.Errorf("status %d: the suggestion must be gone: %s", rec.Code, rec.Body.String())
	}
	if !grades.saved["c1"].Rejected {
		t.Error("the suggestion must be marked rejected")
	}
	if len(judgments.grades) != 0 {
		t.Error("rejecting must not write a judgment")
	}

	page := send(r, http.MethodGet, "/admin/relevance?q=cache", nil, nil, cookie)
	if strings.Contains(page.Body.String(), "AI suggests") {
		t.Error("a rejected suggestion must not appear on the page again")
	}
}

func TestRejectWithoutAssistantIsUnavailable(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: &fakeJudgments{}})
	cookie, csrf := adminSession(t, r)
	rec := send(r, http.MethodPost, "/admin/relevance/suggestion/reject", suggestionForm("cache", "c1"), map[string]string{"X-CSRF-Token": csrf}, cookie)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("status %d, want 503", rec.Code)
	}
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

func TestResetGradesNeedsCSRFAndClearsOnlyThatQuery(t *testing.T) {
	judgments := &fakeJudgments{grades: map[string]map[string]relevance.Grade{
		"cache": {"c1": 2}, "other": {"x": 1},
	}}
	grades := &fakeGrades{saved: map[string]assistant.Suggestion{"c1": {ChunkID: "c1", Grade: 2}}}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: judgments, Grades: grades})
	cookie, csrf := adminSession(t, r)
	form := url.Values{"query": {"cache"}}

	if rec := send(r, http.MethodPost, "/admin/relevance/grades/reset", form, nil, cookie); rec.Code != http.StatusForbidden {
		t.Errorf("without CSRF: status %d, want 403", rec.Code)
	}
	if _, ok := judgments.grades["cache"]; !ok {
		t.Fatal("a request without CSRF must not delete anything")
	}

	rec := send(r, http.MethodPost, "/admin/relevance/grades/reset", form, map[string]string{"X-CSRF-Token": csrf}, cookie)
	if rec.Code != http.StatusOK || rec.Header().Get("HX-Refresh") != "true" {
		t.Errorf("status %d, refresh %q", rec.Code, rec.Header().Get("HX-Refresh"))
	}
	if _, ok := judgments.grades["cache"]; ok {
		t.Error("the query's human grades must be deleted")
	}
	if _, ok := judgments.grades["other"]; !ok {
		t.Error("other queries must keep their grades")
	}
	if len(grades.saved) != 0 {
		t.Error("the query's AI suggestions must be deleted")
	}
}

func TestSuggestGradesIsDisabledWhileHumanGradesExist(t *testing.T) {
	judgments := &fakeJudgments{grades: map[string]map[string]relevance.Grade{"cache": {"c1": 2}}}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: judgments, Grades: &fakeGrades{}})
	cookie, _ := adminSession(t, r)
	body := send(r, http.MethodGet, "/admin/relevance?q=cache", nil, nil, cookie).Body.String()
	if !strings.Contains(body, "Reset grades first") || !strings.Contains(body, "disabled") {
		t.Errorf("Suggest grades must be disabled until the grades are reset: %s", body)
	}
	if !strings.Contains(body, "/admin/relevance/grades/reset") || !strings.Contains(body, "Delete grades") {
		t.Error("the reset button and its confirmation dialog must be shown")
	}
	if strings.Contains(body, "hx-confirm") {
		t.Error("the confirmation must be the page's own dialog, not the browser's")
	}
}

func TestGradedResultsMoveDownAndEvaluateNeedsEveryGrade(t *testing.T) {
	cands := &fakeCandidates{items: []assistant.Stored{{Candidate: assistant.Candidate{Query: "cache"}, Status: "approved"}}}
	judgments := &fakeJudgments{grades: map[string]map[string]relevance.Grade{"cache": {"c1": 1}}}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: judgments, Candidates: cands, Grades: &fakeGrades{}})
	cookie, _ := adminSession(t, r)

	body := send(r, http.MethodGet, "/admin/relevance?q=cache", nil, nil, cookie).Body.String()
	if strings.Index(body, `id="juez-c2"`) > strings.Index(body, `id="juez-c1"`) {
		t.Error("the result still to grade (c2) must come before the graded one (c1)")
	}
	if strings.Contains(body, "Mark as evaluated") || !strings.Contains(body, "left to grade") {
		t.Error("with a result still to grade, the page must not offer to mark the query as evaluated")
	}

	judgments.grades["cache"]["c2"] = 2
	body = send(r, http.MethodGet, "/admin/relevance?q=cache", nil, nil, cookie).Body.String()
	if !strings.Contains(body, "Mark as evaluated") {
		t.Error("once every result is graded, the page must offer to mark the query as evaluated")
	}
}

func TestEvaluateControlsAppearAfterTheLastGrade(t *testing.T) {
	cands := &fakeCandidates{items: []assistant.Stored{{Candidate: assistant.Candidate{Query: "cache"}, Status: "candidate"}}}
	judgments := &fakeJudgments{grades: map[string]map[string]relevance.Grade{"cache": {"c1": 1}}}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: judgments, Candidates: cands, Grades: &fakeGrades{}})
	cookie, csrf := adminSession(t, r)

	page := send(r, http.MethodGet, "/admin/relevance?q=cache", nil, nil, cookie).Body.String()
	if strings.Contains(page, ">candidate</span>") {
		t.Error("the candidate status must not be shown")
	}

	form := url.Values{"query": {"cache"}, "chunk_id": {"c2"}, "document_id": {"d2"}, "url": {"https://a.org/price"}, "grade": {"2"}}
	rec := send(r, http.MethodPost, "/admin/relevance/judgment", form, map[string]string{"X-CSRF-Token": csrf}, cookie)
	if rec.Header().Get("HX-Trigger") != "relevance-changed" {
		t.Errorf("a judgment must notify the page, got %q", rec.Header().Get("HX-Trigger"))
	}

	controls := send(r, http.MethodGet, "/admin/relevance/evaluate-controls?q=cache", nil, nil, cookie).Body.String()
	if !strings.Contains(controls, "Mark as evaluated") {
		t.Errorf("after the last grade the controls must offer to mark the query as evaluated: %s", controls)
	}
}

// fakeSections returns the sections of each document, by section id.
type fakeSections map[string]map[string]string

func (f fakeSections) Chunks(_ context.Context, documentID string) (map[string]string, error) {
	return f[documentID], nil
}

func TestResultsShowTheFullSectionAsSafeHTML(t *testing.T) {
	sections := fakeSections{"d1": {"c1": "## Title\n\nSome **bold** text <script>alert(1)</script> [x](javascript:alert(1))"}}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: &fakeJudgments{}, Sections: sections})
	cookie, _ := adminSession(t, r)

	body := send(r, http.MethodGet, "/admin/relevance?q=cache", nil, nil, cookie).Body.String()
	if !strings.Contains(body, "<h2>Title</h2>") || !strings.Contains(body, "<strong>bold</strong>") {
		t.Errorf("the section must be rendered from its markdown: %s", body)
	}
	if strings.Contains(body, "<script>alert") || strings.Contains(body, "javascript:alert") {
		t.Error("raw HTML and script links from the crawled text must not reach the page")
	}
	if strings.Contains(body, "Show full section") {
		t.Error("the full section is shown from the start, without a button")
	}
}

// A result that is still pending is highlighted, so none is skipped: here the sensitive "Pricing plans"
// result, which has no suggestion, is left for a person.
func TestPendingResultsAreHighlighted(t *testing.T) {
	cands := &fakeCandidates{items: []assistant.Stored{{Candidate: assistant.Candidate{Query: "cache"}, Status: "candidate"}}}
	judgments := &fakeJudgments{grades: map[string]map[string]relevance.Grade{"cache": {"c1": 1}}}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: judgments, Candidates: cands, Grades: &fakeGrades{}})
	cookie, _ := adminSession(t, r)

	body := send(r, http.MethodGet, "/admin/relevance?q=cache", nil, nil, cookie).Body.String()
	for _, want := range []string{"1 result(s) left to grade", `id="fila-c2" class="rounded-xl border border-slate-200 border-l-4 p-4 border-l-amber-400 bg-amber-50"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page must highlight the pending result: missing %q", want)
		}
	}
	if !strings.Contains(body, `id="fila-c1" class="rounded-xl border border-slate-200 border-l-4 p-4 border-l-slate-200 bg-white"`) {
		t.Error("a graded result must not be highlighted")
	}
}

// fakeReports keeps the saved report in memory.
type fakeReports struct {
	payload []byte
	at      time.Time
	saves   int
}

func (f *fakeReports) Save(_ context.Context, payload []byte) error {
	f.payload, f.at, f.saves = payload, time.Now(), f.saves+1
	return nil
}

func (f *fakeReports) Load(context.Context) ([]byte, time.Time, bool, error) {
	return f.payload, f.at, f.payload != nil, nil
}

// The report is calculated once, saved, and shown from the saved copy until it is recalculated.
func TestReportIsSavedAndShownUntilRecalculated(t *testing.T) {
	judgments := &fakeJudgments{grades: map[string]map[string]relevance.Grade{"cache": {"c1": 2, "c2": 0}}}
	reports := &fakeReports{}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: judgments, Reports: reports})
	cookie, _ := adminSession(t, r)

	first := send(r, http.MethodGet, "/admin/relevance/report", nil, nil, cookie).Body.String()
	if reports.saves != 1 {
		t.Fatalf("the first report must be calculated and saved, saves = %d", reports.saves)
	}
	second := send(r, http.MethodGet, "/admin/relevance/report", nil, nil, cookie).Body.String()
	if reports.saves != 1 {
		t.Errorf("a visit must show the saved report, not calculate it again: saves = %d", reports.saves)
	}
	if !strings.Contains(second, "saved; press Recalculate") || strings.Contains(first, "saved; press Recalculate") {
		t.Error("the saved report must say it is saved, and the first calculation must not")
	}
	send(r, http.MethodGet, "/admin/relevance/report?recalculate=1", nil, nil, cookie)
	if reports.saves != 2 {
		t.Errorf("Recalculate must calculate and save again: saves = %d", reports.saves)
	}
}

// recordingSearcher remembers the language each search asked for.
type recordingSearcher struct {
	fakeGradeSearcher
	languages *[]string
}

func (r recordingSearcher) LexicalSearch(ctx context.Context, q search.Query) (search.Page, error) {
	*r.languages = append(*r.languages, q.Language)
	return r.fakeGradeSearcher.LexicalSearch(ctx, q)
}

func (r recordingSearcher) HybridSearch(ctx context.Context, q search.Query) (search.Page, error) {
	*r.languages = append(*r.languages, q.Language)
	return r.fakeGradeSearcher.HybridSearch(ctx, q)
}

// fakeLanguages lists the languages of the index.
type fakeLanguages []string

func (f fakeLanguages) Languages(context.Context) ([]string, error) { return f, nil }

// The language filter limits the search, and the page offers the languages of the index.
func TestRelevanceSearchFiltersByLanguage(t *testing.T) {
	var asked []string
	r := appWithCrawler(t, routes.Deps{
		Search:    recordingSearcher{languages: &asked},
		Judgments: &fakeJudgments{},
		Languages: fakeLanguages{"en", "es"},
	})
	cookie, _ := adminSession(t, r)

	body := send(r, http.MethodGet, "/admin/relevance?q=cache&language=es", nil, nil, cookie).Body.String()
	if len(asked) == 0 {
		t.Fatal("the search did not run")
	}
	for _, lang := range asked {
		if lang != "es" {
			t.Errorf("searches must be limited to es, got %q", lang)
		}
	}
	if !strings.Contains(body, `<option value="es" selected>`) {
		t.Error("the page must show the selected language")
	}
	if !strings.Contains(body, "All languages") {
		t.Error("the page must offer the all-languages choice")
	}
}

// blockingSearcher holds the search until released, so a report stays in progress.
type blockingSearcher struct {
	fakeGradeSearcher
	started chan struct{}
	release chan struct{}
}

func (b blockingSearcher) LexicalSearch(ctx context.Context, q search.Query) (search.Page, error) {
	select {
	case b.started <- struct{}{}:
	default:
	}
	<-b.release
	return b.fakeGradeSearcher.LexicalSearch(ctx, q)
}

// A report in progress is shown as in progress after a reload, Recalculate stays disabled, and a second
// Recalculate does not start another calculation.
func TestReportInProgressSurvivesAReload(t *testing.T) {
	judgments := &fakeJudgments{grades: map[string]map[string]relevance.Grade{"cache": {"c1": 2}}}
	s := blockingSearcher{started: make(chan struct{}, 1), release: make(chan struct{})}
	r := appWithCrawler(t, routes.Deps{Search: s, Judgments: judgments, Reports: &fakeReports{}})
	cookie, _ := adminSession(t, r)

	done := make(chan struct{})
	go func() {
		send(r, http.MethodGet, "/admin/relevance/report?recalculate=1", nil, nil, cookie)
		close(done)
	}()
	<-s.started

	if body := send(r, http.MethodGet, "/admin/relevance/report", nil, nil, cookie).Body.String(); !strings.Contains(body, "Recalculating the report") {
		t.Errorf("while calculating, the report must say so: %s", body)
	}
	page := send(r, http.MethodGet, "/admin/relevance", nil, nil, cookie).Body.String()
	if !strings.Contains(page, `disabled aria-disabled="true"`) {
		t.Error("after a reload, Recalculate must stay disabled while the report is calculated")
	}
	second := send(r, http.MethodGet, "/admin/relevance/report?recalculate=1", nil, nil, cookie).Body.String()
	if !strings.Contains(second, "Recalculating the report") {
		t.Error("a second Recalculate must not start another calculation")
	}

	close(s.release)
	<-done
	if body := send(r, http.MethodGet, "/admin/relevance/report", nil, nil, cookie).Body.String(); strings.Contains(body, "Recalculating the report") {
		t.Error("once finished, the report must be shown")
	}
}
