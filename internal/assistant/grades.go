package assistant

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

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
	Heading string // the section of the page this text belongs to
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
	ClearQuery(ctx context.Context, query string) error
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
	Reranker  Reranker
	ModelName string // stored with each suggestion: the name of the reranker
	Search    Searcher
	Judged    JudgedLookup
	Store     SuggestionStore
	Policy    *Policy // nil: the standard policy
}

// Reranker scores each text against the query. A higher score is a better match, in (0, 1).
type Reranker interface {
	Rerank(ctx context.Context, query string, ids, texts []string) (map[string]float64, error)
}

// perSearch is how many results each search contributes to the pool that is judged.
const perSearch = 10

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

	verdicts, err := g.score(ctx, query, send)
	if err != nil {
		return sum, err
	}
	if err := g.Store.SaveSuggestions(ctx, query, g.ModelName, verdicts); err != nil {
		return sum, fmt.Errorf("saving the suggestions: %w", err)
	}
	sum.Suggested = len(verdicts)
	return sum, nil
}

// Reset removes every suggestion for a query, so the assistant can grade it again.
func (g *GradeService) Reset(ctx context.Context, query string) error {
	return g.Store.ClearQuery(ctx, query)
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
			out = append(out, Item{ChunkID: h.ChunkID, Title: h.Title, URL: h.URL, Heading: h.Heading, Snippet: h.Snippet})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ChunkID < out[j].ChunkID })
	return out, nil
}

// Score thresholds that turn a reranker score into a grade. Calibrated on 32 judgments written by a person
// (3 queries, against the storage's chunk text): 0.68 separates not relevant from relevant, 0.72 picks the
// highest grade. The 1 and 2 split is weak with this little data; recalibrate as judgments grow.
const (
	gradeHighScore  = 0.72 // at or above: 2
	gradePartScore  = 0.68 // at or above: 1
	maxPassageRunes = 3000
)

// gradeFromScore maps a reranker score to a grade 0, 1 or 2.
func gradeFromScore(score float64) int {
	switch {
	case score >= gradeHighScore:
		return 2
	case score >= gradePartScore:
		return 1
	}
	return 0
}

// score asks the reranker for a score per item and turns each score into a suggestion. The reason keeps the
// score, so a person can see why a grade was suggested.
func (g *GradeService) score(ctx context.Context, query string, items []Item) ([]Suggestion, error) {
	ids := make([]string, 0, len(items))
	texts := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.ChunkID)
		texts = append(texts, passageText(it))
	}
	scores, err := g.Reranker.Rerank(ctx, query, ids, texts)
	if err != nil {
		return nil, err
	}
	out := make([]Suggestion, 0, len(items))
	for _, it := range items {
		s, ok := scores[it.ChunkID]
		if !ok {
			continue
		}
		out = append(out, Suggestion{
			ChunkID: it.ChunkID,
			Grade:   gradeFromScore(s),
			Reason:  fmt.Sprintf("Reranker score %.2f for this section.", s),
		})
	}
	return out, nil
}

// passageText is the text the reranker reads for a result: its page title, its section and its text.
func passageText(it Item) string {
	text := strings.NewReplacer("<mark>", "", "</mark>", "").Replace(it.Snippet)
	parts := []string{it.Title}
	if it.Heading != "" {
		parts = append(parts, it.Heading)
	}
	parts = append(parts, text)
	s := strings.Join(parts, "\n")
	if r := []rune(s); len(r) > maxPassageRunes {
		s = string(r[:maxPassageRunes])
	}
	return s
}

// Suggestions returns the suggestions saved for a query.
func (g *GradeService) Suggestions(ctx context.Context, query string) (map[string]Suggestion, error) {
	return g.Store.Suggestions(ctx, query)
}
