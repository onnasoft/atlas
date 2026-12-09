package routes_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/assistant"
	"github.com/onnasoft/atlas/internal/search"
)

// fakeCandidates keeps candidate queries in memory, in the order they were added.
type fakeCandidates struct {
	items []assistant.Stored
}

func (f *fakeCandidates) List(context.Context) ([]assistant.Stored, error) {
	return f.items, nil
}

func (f *fakeCandidates) SetStatus(_ context.Context, query, status string) (assistant.Stored, bool, error) {
	for i := range f.items {
		if f.items[i].Query == query {
			f.items[i].Status = status
			return f.items[i], true, nil
		}
	}
	return assistant.Stored{}, false, nil
}

func (f *fakeCandidates) SetEvaluated(_ context.Context, query string, evaluated bool) (bool, error) {
	for i := range f.items {
		if f.items[i].Query == query {
			f.items[i].Evaluated = evaluated
			return true, nil
		}
	}
	return false, nil
}

func TestEvaluateNeedsCSRFAndOffersTheNextQuery(t *testing.T) {
	cands := &fakeCandidates{items: []assistant.Stored{
		{Candidate: assistant.Candidate{Query: "first query"}, Status: "approved"},
		{Candidate: assistant.Candidate{Query: "second query"}, Status: "candidate"},
	}}
	r := appWithCrawler(t, routes.Deps{Search: fakeRelevanceSearcher{}, Judgments: &fakeJudgments{}, Candidates: cands})
	cookie, csrf := adminSession(t, r)
	form := url.Values{"query": {"first query"}, "evaluated": {"1"}}

	if rec := send(r, http.MethodPost, "/admin/relevance/candidate/evaluate", form, nil, cookie); rec.Code != http.StatusForbidden {
		t.Errorf("without CSRF: status %d, want 403", rec.Code)
	}
	if cands.items[0].Evaluated {
		t.Fatal("a request without CSRF must not close the query")
	}

	rec := send(r, http.MethodPost, "/admin/relevance/candidate/evaluate", form, map[string]string{"X-CSRF-Token": csrf}, cookie)
	if rec.Code != http.StatusOK || rec.Header().Get("HX-Refresh") != "true" || !cands.items[0].Evaluated {
		t.Fatalf("status %d, refresh %q, evaluated %v", rec.Code, rec.Header().Get("HX-Refresh"), cands.items[0].Evaluated)
	}
	if cands.items[0].Status != "approved" {
		t.Error("closing a query must not change its status")
	}

	page := send(r, http.MethodGet, "/admin/relevance?q=first+query", nil, nil, cookie).Body.String()
	if !strings.Contains(page, "Reopen") || !strings.Contains(page, "Take next query: second query") {
		t.Errorf("a closed query must offer to reopen it and to take the next one: %s", page)
	}
}

func TestRelevancePageListsSuggestedQueries(t *testing.T) {
	cands := &fakeCandidates{items: []assistant.Stored{
		{Candidate: assistant.Candidate{Query: "cloud migration services", Language: "en", Rationale: "IT leaders", DocumentIDs: []string{"d1"}}, Status: "approved"},
	}}
	r := appWithCrawler(t, routes.Deps{Search: fakeRelevanceSearcher{}, Judgments: &fakeJudgments{}, Candidates: cands})
	cookie, _ := adminSession(t, r)

	page := send(r, http.MethodGet, "/admin/relevance", nil, nil, cookie)
	body := page.Body.String()
	if page.Code != http.StatusOK || !strings.Contains(body, "Suggested queries") || !strings.Contains(body, "cloud migration services") {
		t.Errorf("status %d; the page must list the suggested queries: %s", page.Code, body)
	}
	if !strings.Contains(body, "approved") {
		t.Errorf("the status must be shown: %s", body)
	}
}

func TestRelevanceReviewChangesStatusWithCSRF(t *testing.T) {
	cands := &fakeCandidates{items: []assistant.Stored{
		{Candidate: assistant.Candidate{Query: "etag validation", Language: "en", DocumentIDs: []string{"d1"}}, Status: "candidate"},
	}}
	r := appWithCrawler(t, routes.Deps{Search: fakeRelevanceSearcher{}, Judgments: &fakeJudgments{}, Candidates: cands})
	cookie, csrf := adminSession(t, r)

	form := url.Values{"query": {"etag validation"}, "status": {"approved"}}
	rec := send(r, http.MethodPost, "/admin/relevance/candidate", form, map[string]string{"X-CSRF-Token": csrf}, cookie)
	if rec.Code != http.StatusOK || cands.items[0].Status != "approved" {
		t.Fatalf("status %d, stored status %q: %s", rec.Code, cands.items[0].Status, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "etag validation") {
		t.Errorf("the reply must be the updated row: %s", rec.Body.String())
	}

	rec = send(r, http.MethodPost, "/admin/relevance/candidate", form, nil, cookie)
	if rec.Code != http.StatusForbidden {
		t.Errorf("without the CSRF token: status %d, want 403", rec.Code)
	}
}

func TestRelevanceReviewRejectsInvalidStatus(t *testing.T) {
	cands := &fakeCandidates{items: []assistant.Stored{{Candidate: assistant.Candidate{Query: "x"}, Status: "candidate"}}}
	r := appWithCrawler(t, routes.Deps{Search: fakeRelevanceSearcher{}, Judgments: &fakeJudgments{}, Candidates: cands})
	cookie, csrf := adminSession(t, r)

	form := url.Values{"query": {"x"}, "status": {"deleted"}}
	rec := send(r, http.MethodPost, "/admin/relevance/candidate", form, map[string]string{"X-CSRF-Token": csrf}, cookie)
	if rec.Code != http.StatusBadRequest || cands.items[0].Status != "candidate" {
		t.Errorf("status %d, stored %q; an unknown status must be refused", rec.Code, cands.items[0].Status)
	}
}

func TestRelevanceSuggestRunsTheAssistantWithCSRF(t *testing.T) {
	calls := 0
	suggest := func(context.Context) (assistant.Result, error) {
		calls++
		return assistant.Result{Added: 3}, nil
	}
	r := appWithCrawler(t, routes.Deps{Search: fakeRelevanceSearcher{}, Judgments: &fakeJudgments{}, Suggest: suggest})
	cookie, csrf := adminSession(t, r)

	rec := send(r, http.MethodPost, "/admin/relevance/suggest", nil, nil, cookie)
	if rec.Code != http.StatusForbidden || calls != 0 {
		t.Errorf("without CSRF: status %d, calls %d; want 403 and no call", rec.Code, calls)
	}

	rec = send(r, http.MethodPost, "/admin/relevance/suggest", nil, map[string]string{"X-CSRF-Token": csrf}, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `id="job-candidates"`) {
		t.Fatalf("status %d: the reply must be the job panel: %s", rec.Code, rec.Body.String())
	}
	done := waitJob(t, r, cookie, "/admin/relevance/jobs/candidates")
	if calls != 1 || done.Header().Get("HX-Refresh") != "true" || !strings.Contains(done.Body.String(), "Added 3 new") {
		t.Errorf("calls %d, refresh %q: %s", calls, done.Header().Get("HX-Refresh"), done.Body.String())
	}
}

func TestRelevanceSuggestShowsErrorsAndNeedsConfiguration(t *testing.T) {
	failing := func(context.Context) (assistant.Result, error) {
		return assistant.Result{}, errors.New("the model provider responded 401: invalid key")
	}
	r := appWithCrawler(t, routes.Deps{Search: fakeRelevanceSearcher{}, Judgments: &fakeJudgments{}, Suggest: failing})
	cookie, csrf := adminSession(t, r)
	send(r, http.MethodPost, "/admin/relevance/suggest", nil, map[string]string{"X-CSRF-Token": csrf}, cookie)
	done := waitJob(t, r, cookie, "/admin/relevance/jobs/candidates")
	if !strings.Contains(done.Body.String(), "invalid key") || !strings.Contains(done.Body.String(), "text-red-700") {
		t.Errorf("the error must be shown on the panel: %s", done.Body.String())
	}

	r = appWithCrawler(t, routes.Deps{Search: fakeRelevanceSearcher{}, Judgments: &fakeJudgments{}})
	cookie, csrf = adminSession(t, r)
	rec := send(r, http.MethodPost, "/admin/relevance/suggest", nil, map[string]string{"X-CSRF-Token": csrf}, cookie)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("not configured: status %d, want 503", rec.Code)
	}
}

// Suggested queries are shown ten to a page, with links to the other pages.
func TestSuggestedQueriesArePaginated(t *testing.T) {
	var items []assistant.Stored
	for i := 1; i <= 25; i++ {
		items = append(items, assistant.Stored{Candidate: assistant.Candidate{Query: fmt.Sprintf("query %02d", i)}, Status: "candidate"})
	}
	cands := &fakeCandidates{items: items}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: &fakeJudgments{}, Candidates: cands})
	cookie, _ := adminSession(t, r)

	page2 := send(r, http.MethodGet, "/admin/relevance?page=2", nil, nil, cookie).Body.String()
	if !strings.Contains(page2, "query 11") || !strings.Contains(page2, "query 20") || strings.Contains(page2, "query 10<") || strings.Contains(page2, "query 21") {
		t.Errorf("page 2 must show queries 11 to 20 only")
	}
	if !strings.Contains(page2, `aria-current="page"`) || !strings.Contains(page2, `href="/admin/relevance?page=3"`) {
		t.Error("page 2 must mark itself and link to page 3")
	}
	last := send(r, http.MethodGet, "/admin/relevance?page=9", nil, nil, cookie).Body.String()
	if !strings.Contains(last, "query 25") {
		t.Error("a page past the end must show the last page")
	}
}

// Queries still to approve or to evaluate come before the evaluated and the rejected ones.
func TestPendingSuggestedQueriesComeFirst(t *testing.T) {
	cands := &fakeCandidates{items: []assistant.Stored{
		{Candidate: assistant.Candidate{Query: "done query"}, Status: "approved", Evaluated: true},
		{Candidate: assistant.Candidate{Query: "dropped query"}, Status: "rejected"},
		{Candidate: assistant.Candidate{Query: "to approve"}, Status: "candidate"},
		{Candidate: assistant.Candidate{Query: "to evaluate"}, Status: "approved"},
	}}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: &fakeJudgments{}, Candidates: cands})
	cookie, _ := adminSession(t, r)

	body := send(r, http.MethodGet, "/admin/relevance", nil, nil, cookie).Body.String()
	order := []string{"to approve", "to evaluate", "done query", "dropped query"}
	last := -1
	for _, q := range order {
		i := strings.Index(body, ">"+q+"<")
		if i < 0 {
			i = strings.Index(body, q)
		}
		if i < 0 || i < last {
			t.Fatalf("%q must appear in the order %v", q, order)
		}
		last = i
	}
}

// The language filter shows only the suggested queries of that language.
func TestSuggestedQueriesFilterByLanguage(t *testing.T) {
	cands := &fakeCandidates{items: []assistant.Stored{
		{Candidate: assistant.Candidate{Query: "english one", Language: "en"}, Status: "candidate"},
		{Candidate: assistant.Candidate{Query: "consulta espanola", Language: "es"}, Status: "candidate"},
	}}
	r := appWithCrawler(t, routes.Deps{Search: fakeGradeSearcher{}, Judgments: &fakeJudgments{}, Candidates: cands, Languages: fakeLanguages{"en", "es"}})
	cookie, _ := adminSession(t, r)

	body := send(r, http.MethodGet, "/admin/relevance?qlang=es", nil, nil, cookie).Body.String()
	if !strings.Contains(body, "consulta espanola") || strings.Contains(body, "english one") {
		t.Error("the filter must show only the Spanish suggested queries")
	}
	if !strings.Contains(body, `<option value="es" selected>`) {
		t.Error("the filter must show the selected language")
	}
}

// twoSectionsSearcher returns two sections of one document, and one section of another.
type twoSectionsSearcher struct{}

func (twoSectionsSearcher) LexicalSearch(context.Context, search.Query) (search.Page, error) {
	return search.Page{Total: 3, Hits: []search.Hit{
		{ChunkID: "c1", DocumentID: "doc-a", URL: "https://a.org/x", Title: "Document A", Snippet: "first match"},
		{ChunkID: "c2", DocumentID: "doc-a", URL: "https://a.org/x", Title: "Document A", Snippet: "second match"},
		{ChunkID: "c3", DocumentID: "doc-b", URL: "https://b.org/y", Title: "Document B", Snippet: "other"},
	}}, nil
}

func (twoSectionsSearcher) HybridSearch(ctx context.Context, q search.Query) (search.Page, error) {
	return twoSectionsSearcher{}.LexicalSearch(ctx, q)
}

// A document appears once in the search results, with the number of other matching sections.
func TestSearchShowsEachDocumentOnce(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{Search: twoSectionsSearcher{}})
	cookie, _ := adminSession(t, r)

	body := send(r, http.MethodGet, "/admin/search-results?q=match", nil, nil, cookie).Body.String()
	if strings.Count(body, "Document A") != 1 {
		t.Errorf("Document A must be listed once, got %d times", strings.Count(body, "Document A"))
	}
	if !strings.Contains(body, "1 more section(s) of this document match") {
		t.Error("the other matching section must be counted")
	}
	if !strings.Contains(body, "Document B") {
		t.Error("the other document must still be listed")
	}
}
