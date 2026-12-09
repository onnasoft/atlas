package relevance

import (
	"context"
	"sort"

	"github.com/onnasoft/atlas/internal/search"
)

// Searcher is the search being evaluated. *storage.Client fulfills it.
type Searcher interface {
	LexicalSearch(ctx context.Context, q search.Query) (search.Page, error)
	HybridSearch(ctx context.Context, q search.Query) (search.Page, error)
}

// Judgment is the grade of a chunk for a query. URL and DocumentID are stored for display.
type Judgment struct {
	Query      string
	ChunkID    string
	DocumentID string
	URL        string
	Grade      Grade
}

// Store keeps the judgments.
type Store interface {
	Set(ctx context.Context, j Judgment) error
	Clear(ctx context.Context, query, chunkID string) error
	// ClearQuery removes every judgment of a query.
	ClearQuery(ctx context.Context, query string) error
	// ForQuery returns the grade of each judged chunk for the query, by chunk id.
	ForQuery(ctx context.Context, query string) (map[string]Grade, error)
	// Queries returns the queries that have at least one judgment, sorted.
	Queries(ctx context.Context) ([]string, error)
}

// Evaluation is the result of evaluating a search over a judged query.
type Evaluation struct {
	Evaluable bool  // false if the query has no judged relevant chunk
	Score     Score // valid only if Evaluable
}

// QueryResult is the evaluation of a judged query with lexical and with hybrid search.
type QueryResult struct {
	Query   string
	Judged  int // chunks judged for the query, including those with grade 0
	Lexical Evaluation
	Hybrid  Evaluation
}

// Comparison holds the averages of each mode over the evaluable queries.
type Comparison struct {
	Lexical Summary
	Hybrid  Summary
}

// Report runs each judged query with lexical and with hybrid search, and compares them with their
// judgments. Unjudged results count as not relevant. k is the depth of the evaluation.
func Report(ctx context.Context, s Searcher, st Store, k int) ([]QueryResult, Comparison, error) {
	queries, err := st.Queries(ctx)
	if err != nil {
		return nil, Comparison{}, err
	}
	results := make([]QueryResult, 0, len(queries))
	var lex, hyb []Score
	for _, q := range queries {
		judgments, err := st.ForQuery(ctx, q)
		if err != nil {
			return nil, Comparison{}, err
		}
		lexEval, err := evaluate(ctx, judgments, q, k, func(ctx context.Context, sq search.Query) (search.Page, error) {
			return s.LexicalSearch(ctx, sq)
		})
		if err != nil {
			return nil, Comparison{}, err
		}
		hybEval, err := evaluate(ctx, judgments, q, k, func(ctx context.Context, sq search.Query) (search.Page, error) {
			return s.HybridSearch(ctx, sq)
		})
		if err != nil {
			return nil, Comparison{}, err
		}
		results = append(results, QueryResult{Query: q, Judged: len(judgments), Lexical: lexEval, Hybrid: hybEval})
		if lexEval.Evaluable {
			lex = append(lex, lexEval.Score)
		}
		if hybEval.Evaluable {
			hyb = append(hyb, hybEval.Score)
		}
	}
	sort.SliceStable(results, func(i, j int) bool { return results[i].Query < results[j].Query })
	return results, Comparison{Lexical: Mean(lex), Hybrid: Mean(hyb)}, nil
}

// evaluate runs a search over the query and compares it with that query's judgments.
func evaluate(ctx context.Context, judgments map[string]Grade, q string, k int,
	buscar func(context.Context, search.Query) (search.Page, error)) (Evaluation, error) {
	page, err := buscar(ctx, search.Query{Text: q, Limit: k})
	if err != nil {
		return Evaluation{}, err
	}
	ranked := make([]Grade, len(page.Hits))
	for i, h := range page.Hits {
		ranked[i] = judgments[h.ChunkID] // 0 if it is not judged
	}
	judged := make([]Grade, 0, len(judgments))
	for _, g := range judgments {
		judged = append(judged, g)
	}
	sc, ok := Evaluate(ranked, judged, k)
	for _, h := range page.Hits {
		if _, juzgado := judgments[h.ChunkID]; !juzgado {
			sc.Unjudged++
		}
	}
	return Evaluation{Evaluable: ok, Score: sc}, nil
}
