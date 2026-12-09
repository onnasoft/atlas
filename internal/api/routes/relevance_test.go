package routes_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/relevance"
	"github.com/onnasoft/atlas/internal/search"
)

// fakeRelevanceSearcher always returns the same results.
type fakeRelevanceSearcher struct{}

func (b fakeRelevanceSearcher) HybridSearch(ctx context.Context, q search.Query) (search.Page, error) {
	return b.LexicalSearch(ctx, q)
}

func (fakeRelevanceSearcher) LexicalSearch(_ context.Context, q search.Query) (search.Page, error) {
	return search.Page{Hits: []search.Hit{
		{ChunkID: "c1", DocumentID: "d1", URL: "https://a.org/cache", Title: "Cache <b>HTTP</b>",
			Heading: "Intro", Snippet: "the <mark>cache</mark> <script>alert(1)</script>", Score: 2.5},
		{ChunkID: "c2", DocumentID: "d2", URL: "https://a.org/other", Title: "Other", Snippet: "text", Score: 1},
	}}, nil
}

// fakeJudgments stores judgments in memory and records the calls.
type fakeJudgments struct {
	mu     sync.Mutex
	grades map[string]map[string]relevance.Grade
	errSet error
}

func (a *fakeJudgments) Set(_ context.Context, j relevance.Judgment) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.errSet != nil {
		return a.errSet
	}
	if a.grades == nil {
		a.grades = map[string]map[string]relevance.Grade{}
	}
	if a.grades[j.Query] == nil {
		a.grades[j.Query] = map[string]relevance.Grade{}
	}
	a.grades[j.Query][j.ChunkID] = j.Grade
	return nil
}

func (a *fakeJudgments) ClearQuery(_ context.Context, query string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.grades, query)
	return nil
}

func (a *fakeJudgments) Clear(_ context.Context, query, chunkID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.grades[query], chunkID)
	return nil
}

func (a *fakeJudgments) ForQuery(_ context.Context, query string) (map[string]relevance.Grade, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]relevance.Grade{}
	for k, v := range a.grades[query] {
		out[k] = v
	}
	return out, nil
}

func (a *fakeJudgments) Queries(_ context.Context) ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var qs []string
	for q, m := range a.grades {
		if len(m) > 0 {
			qs = append(qs, q)
		}
	}
	return qs, nil
}

func TestRelevanceRequiresSession(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{Search: fakeRelevanceSearcher{}, Judgments: &fakeJudgments{}})
	rec := send(r, http.MethodGet, "/admin/relevance?q=cache", nil, nil, nil)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "/login") {
		t.Errorf("no session: status %d, Location %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestRelevanceShowsEscapedResults(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{Search: fakeRelevanceSearcher{}, Judgments: &fakeJudgments{}})
	cookie, _ := adminSession(t, r)

	rec := send(r, http.MethodGet, "/admin/relevance?q=cache", nil, nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `the <mark>cache</mark>`) {
		t.Error("the chunk must keep its <mark> tags")
	}
	if strings.Contains(body, "<script>alert(1)</script>") || strings.Contains(body, "<b>HTTP</b>") {
		t.Error("the text of crawled pages must not be interpreted as HTML")
	}
	if !strings.Contains(body, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Error("the script must appear escaped")
	}
	for _, value := range []string{`name="grade" value="0"`, `name="grade" value="2"`, `name="grade" value="clear"`} {
		if !strings.Contains(body, value) {
			t.Errorf("missing the %s button", value)
		}
	}
	if !strings.Contains(body, `hx-get="/admin/relevance/report"`) {
		t.Error("the page must load the report")
	}
}

func TestRelevanceWithoutDatabaseWarns(t *testing.T) {
	r := appWithCrawler(t, routes.Deps{Search: fakeRelevanceSearcher{}})
	cookie, _ := adminSession(t, r)
	rec := send(r, http.MethodGet, "/admin/relevance?q=x", nil, nil, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "database.url") {
		t.Errorf("no database must warn: status %d", rec.Code)
	}
}

func TestRelevanciaGuardaYLimpiaJuicios(t *testing.T) {
	store := &fakeJudgments{}
	r := appWithCrawler(t, routes.Deps{Search: fakeRelevanceSearcher{}, Judgments: store})
	cookie, csrf := adminSession(t, r)
	headers := map[string]string{"X-CSRF-Token": csrf}

	form := url.Values{"query": {"cache"}, "chunk_id": {"c1"}, "document_id": {"d1"}, "url": {"https://a.org/cache"}, "grade": {"2"}}
	rec := send(r, http.MethodPost, "/admin/relevance/judgment", form, headers, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("juicio: status %d: %s", rec.Code, rec.Body.String())
	}
	if store.grades["cache"]["c1"] != 2 {
		t.Errorf("saved grade = %v", store.grades)
	}
	if !strings.Contains(rec.Body.String(), `id="juez-c1"`) || !strings.Contains(rec.Body.String(), `aria-pressed="true"`) {
		t.Errorf("the response must be the row's form with the grade marked: %s", rec.Body.String())
	}

	form.Set("grade", "clear")
	rec = send(r, http.MethodPost, "/admin/relevance/judgment", form, headers, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("limpiar: status %d", rec.Code)
	}
	if _, ok := store.grades["cache"]["c1"]; ok {
		t.Error("clear must remove the judgment")
	}

	form.Set("grade", "7")
	if rec := send(r, http.MethodPost, "/admin/relevance/judgment", form, headers, cookie); rec.Code != http.StatusBadRequest {
		t.Errorf("nota 7: status %d, want 400", rec.Code)
	}
	form.Set("grade", "1")
	form.Set("query", "")
	if rec := send(r, http.MethodPost, "/admin/relevance/judgment", form, headers, cookie); rec.Code != http.StatusBadRequest {
		t.Errorf("empty query: status %d, want 400", rec.Code)
	}
}

func TestRelevanceJudgmentRequiresCSRF(t *testing.T) {
	store := &fakeJudgments{}
	r := appWithCrawler(t, routes.Deps{Search: fakeRelevanceSearcher{}, Judgments: store})
	cookie, _ := adminSession(t, r)
	form := url.Values{"query": {"x"}, "chunk_id": {"c1"}, "grade": {"1"}}
	rec := send(r, http.MethodPost, "/admin/relevance/judgment", form, nil, cookie)
	if rec.Code == http.StatusOK {
		t.Error("a judgment without a CSRF token must not be saved")
	}
	if len(store.grades) != 0 {
		t.Errorf("there must be no judgments: %v", store.grades)
	}
}

func TestRelevanciaInformeCalculaMetricas(t *testing.T) {
	store := &fakeJudgments{grades: map[string]map[string]relevance.Grade{
		"cache": {"c1": 2, "c3": 1},
	}}
	r := appWithCrawler(t, routes.Deps{Search: fakeRelevanceSearcher{}, Judgments: store})
	cookie, _ := adminSession(t, r)

	rec := send(r, http.MethodGet, "/admin/relevance/report", nil, nil, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("informe: status %d", rec.Code)
	}
	body := rec.Body.String()
	// c1 (highly relevant) is the first result: MRR = 1. c3 is not returned: recall = 1/2.
	if !strings.Contains(body, ">1.000<") || !strings.Contains(body, ">0.500<") {
		t.Errorf("report without the expected metrics: %s", body)
	}
	if !strings.Contains(body, "/admin/relevance?q=cache") {
		t.Error("the report must link each query so it can be opened")
	}
}

// mixedSearcher returns different results in lexical and hybrid, with a repeated chunk.
type mixedSearcher struct{}

func (mixedSearcher) LexicalSearch(_ context.Context, q search.Query) (search.Page, error) {
	return search.Page{Hits: []search.Hit{
		{ChunkID: "c1", DocumentID: "d1", URL: "https://a.org/1", Title: "Uno", Snippet: "x"},
		{ChunkID: "c2", DocumentID: "d2", URL: "https://a.org/2", Title: "Dos", Snippet: "y"},
	}}, nil
}

func (mixedSearcher) HybridSearch(_ context.Context, q search.Query) (search.Page, error) {
	return search.Page{Hits: []search.Hit{
		{ChunkID: "c3", DocumentID: "d3", URL: "https://a.org/3", Title: "Tres", Snippet: "z"},
		{ChunkID: "c1", DocumentID: "d1", URL: "https://a.org/1", Title: "Uno", Snippet: "x"},
	}}, nil
}

func TestRelevanciaJuegaConLaUnionDeLexicoEHibrido(t *testing.T) {
	store := &fakeJudgments{}
	r := appWithCrawler(t, routes.Deps{Search: mixedSearcher{}, Judgments: store})
	cookie, _ := adminSession(t, r)

	rec := send(r, http.MethodGet, "/admin/relevance?q=cache", nil, nil, cookie)
	body := rec.Body.String()
	for _, id := range []string{`id="fila-c1"`, `id="fila-c2"`, `id="fila-c3"`} {
		if strings.Count(body, id) != 1 {
			t.Errorf("%s must appear once in the judgment list; body: %s", id, body)
		}
	}
	// No visible score or origin: whoever judges cannot see which mode each result came from.
	if strings.Contains(body, `title="Search score"`) {
		t.Error("the judgment list must not show the search score")
	}
}
