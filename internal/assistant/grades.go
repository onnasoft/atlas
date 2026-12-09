package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/onnasoft/atlas/internal/relevance"
	"github.com/onnasoft/atlas/internal/search"
)

// Suggestion is a grade the assistant proposes for one result. It is not a judgment: the report counts
// only judgments written by people, so a suggestion has no effect until a person grades the result.
type Suggestion struct {
	ChunkID  string
	Grade    int // 0, 1 or 2
	Reason   string
	Rejected bool // a person rejected it: it is hidden and not proposed again
}

// Item is a result sent to the model for a grade.
type Item struct {
	ChunkID string
	Title   string
	URL     string
	Snippet string
}

// GradeSummary reports what SuggestGrades did for a query.
type GradeSummary struct {
	QueryExpert bool   // the query itself needs expert review: nothing was suggested
	QueryReason string // the term that made the query sensitive
	Suggested   int    // results that received a suggestion
	ExpertOnly  int    // results left for expert review because their text is sensitive
	Judged      int    // results a person already graded; they were not sent to the model
}

// SuggestionStore keeps the suggestions and reads them back.
type SuggestionStore interface {
	SaveSuggestions(ctx context.Context, query, model string, sugg []Suggestion) error
	Suggestions(ctx context.Context, query string) (map[string]Suggestion, error)
	Reject(ctx context.Context, query, chunkID string) error
}

// JudgedLookup returns the grades people have already written for a query.
type JudgedLookup interface {
	ForQuery(ctx context.Context, query string) (map[string]relevance.Grade, error)
}

// Searcher is the search both lexical and hybrid results come from.
type Searcher interface {
	LexicalSearch(ctx context.Context, q search.Query) (search.Page, error)
	HybridSearch(ctx context.Context, q search.Query) (search.Page, error)
}

// GradeService suggests grades for the results of a query.
type GradeService struct {
	Model     Model
	ModelName string
	Search    Searcher
	Judged    JudgedLookup
	Store     SuggestionStore
	Policy    *Policy // nil: the standard policy
}

// perSearch is how many results each search contributes to the pool that is judged.
const perSearch = 10

const gradeSystemPrompt = `You grade search results for a search engine over public web documents.
For each result, grade how well it answers the query: 0 = not relevant, 1 = partly relevant, 2 = highly
relevant. Base the grade only on the text you are shown. Give a short reason, one sentence. Reply only with
a JSON array, with no prose and no code fences.`

// SuggestGrades grades the results of a query that people have not graded yet, and saves the suggestions.
// Results whose text is sensitive are not sent to the model. A query that is sensitive gets no suggestions.
func (g *GradeService) SuggestGrades(ctx context.Context, query string) (GradeSummary, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return GradeSummary{}, errors.New("the query is empty")
	}
	if sensitive, reason := g.Policy.IsSensitive(query); sensitive {
		return GradeSummary{QueryExpert: true, QueryReason: reason}, nil
	}

	items, err := g.pool(ctx, query)
	if err != nil {
		return GradeSummary{}, err
	}
	judged, err := g.Judged.ForQuery(ctx, query)
	if err != nil {
		return GradeSummary{}, err
	}
	known, err := g.Store.Suggestions(ctx, query)
	if err != nil {
		return GradeSummary{}, err
	}

	var sum GradeSummary
	var send []Item
	for _, it := range items {
		if _, done := judged[it.ChunkID]; done {
			sum.Judged++
			continue
		}
		if k, ok := known[it.ChunkID]; ok && k.Rejected {
			continue
		}
		if sensitive, _ := g.Policy.IsSensitive(it.Title + " " + it.Snippet); sensitive {
			sum.ExpertOnly++
			continue
		}
		send = append(send, it)
	}
	if len(send) == 0 {
		return sum, nil
	}

	verdicts, err := JudgeResults(ctx, g.Model, query, send)
	if err != nil {
		return sum, err
	}
	if err := g.Store.SaveSuggestions(ctx, query, g.ModelName, verdicts); err != nil {
		return sum, fmt.Errorf("saving the suggestions: %w", err)
	}
	sum.Suggested = len(verdicts)
	return sum, nil
}

// Reject hides the assistant's suggestion for a result and stops it from being proposed again.
func (g *GradeService) Reject(ctx context.Context, query, chunkID string) error {
	return g.Store.Reject(ctx, query, chunkID)
}

// pool returns the results of the lexical and hybrid searches, without repeating a chunk.
func (g *GradeService) pool(ctx context.Context, query string) ([]Item, error) {
	lex, err := g.Search.LexicalSearch(ctx, search.Query{Text: query, Limit: perSearch})
	if err != nil {
		return nil, err
	}
	hyb, err := g.Search.HybridSearch(ctx, search.Query{Text: query, Limit: perSearch})
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []Item
	for _, page := range []search.Page{lex, hyb} {
		for _, h := range page.Hits {
			if seen[h.ChunkID] {
				continue
			}
			seen[h.ChunkID] = true
			out = append(out, Item{ChunkID: h.ChunkID, Title: h.Title, URL: h.URL, Snippet: h.Snippet})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ChunkID < out[j].ChunkID })
	return out, nil
}

// JudgeResults asks the model for a grade for each item and validates the answer. Entries that name an
// unknown chunk, a grade outside 0 to 2, or repeat a chunk are dropped.
func JudgeResults(ctx context.Context, m Model, query string, items []Item) ([]Suggestion, error) {
	raw, err := m.Complete(ctx, gradeSystemPrompt, gradePrompt(query, items))
	if err != nil {
		return nil, err
	}
	return parseGrades(raw, items)
}

func gradePrompt(query string, items []Item) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Query: %q\n\nGrade each result. Each element of the array is an object with:\n", query)
	b.WriteString(`- "chunk_id": the id of the result (string)` + "\n")
	b.WriteString(`- "grade": 0, 1 or 2 (integer)` + "\n")
	b.WriteString(`- "reason": one short sentence (string)` + "\n\nResults:\n")
	for _, it := range items {
		snippet := strings.NewReplacer("<mark>", "", "</mark>", "").Replace(it.Snippet)
		if utf8.RuneCountInString(snippet) > MaxExcerpt {
			snippet = string([]rune(snippet)[:MaxExcerpt])
		}
		fmt.Fprintf(&b, "\n- chunk_id: %s\n  title: %s\n  url: %s\n  text: %s\n", it.ChunkID, it.Title, it.URL, snippet)
	}
	return b.String()
}

func parseGrades(raw string, items []Item) ([]Suggestion, error) {
	start := strings.Index(raw, "[")
	end := strings.LastIndex(raw, "]")
	if start < 0 || end < start {
		return nil, errors.New("the model did not return a JSON array")
	}
	var list []struct {
		ChunkID string `json:"chunk_id"`
		Grade   int    `json:"grade"`
		Reason  string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(raw[start:end+1]), &list); err != nil {
		return nil, fmt.Errorf("the model's array is not valid JSON: %w", err)
	}
	known := make(map[string]bool, len(items))
	for _, it := range items {
		known[it.ChunkID] = true
	}
	seen := map[string]bool{}
	var out []Suggestion
	for _, e := range list {
		if !known[e.ChunkID] || seen[e.ChunkID] || e.Grade < 0 || e.Grade > 2 {
			continue
		}
		seen[e.ChunkID] = true
		reason := strings.TrimSpace(e.Reason)
		if utf8.RuneCountInString(reason) > 300 {
			reason = string([]rune(reason)[:300])
		}
		out = append(out, Suggestion{ChunkID: e.ChunkID, Grade: e.Grade, Reason: reason})
	}
	if len(out) == 0 {
		return nil, errors.New("the model returned no valid grades")
	}
	return out, nil
}

// Suggestions returns the suggestions saved for a query.
func (g *GradeService) Suggestions(ctx context.Context, query string) (map[string]Suggestion, error) {
	return g.Store.Suggestions(ctx, query)
}
