package routes_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/assistant"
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
	if rec.Code != http.StatusOK || calls != 1 || rec.Header().Get("HX-Refresh") != "true" {
		t.Errorf("status %d, calls %d, HX-Refresh %q; want 200, one call and a refresh", rec.Code, calls, rec.Header().Get("HX-Refresh"))
	}
}

func TestRelevanceSuggestShowsErrorsAndNeedsConfiguration(t *testing.T) {
	failing := func(context.Context) (assistant.Result, error) {
		return assistant.Result{}, errors.New("the model provider responded 401: invalid key")
	}
	r := appWithCrawler(t, routes.Deps{Search: fakeRelevanceSearcher{}, Judgments: &fakeJudgments{}, Suggest: failing})
	cookie, csrf := adminSession(t, r)
	rec := send(r, http.MethodPost, "/admin/relevance/suggest", nil, map[string]string{"X-CSRF-Token": csrf}, cookie)
	if !strings.Contains(rec.Body.String(), "Could not generate suggestions") || !strings.Contains(rec.Body.String(), "invalid key") {
		t.Errorf("the error must be shown on the page: %s", rec.Body.String())
	}

	r = appWithCrawler(t, routes.Deps{Search: fakeRelevanceSearcher{}, Judgments: &fakeJudgments{}})
	cookie, csrf = adminSession(t, r)
	rec = send(r, http.MethodPost, "/admin/relevance/suggest", nil, map[string]string{"X-CSRF-Token": csrf}, cookie)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("not configured: status %d, want 503", rec.Code)
	}
}
