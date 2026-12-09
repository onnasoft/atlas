package relevance

import (
	"context"
	"errors"
	"math"
	"sort"
	"testing"

	"github.com/onnasoft/atlas/internal/search"
)

// fixedSearcher returns, for each query, the chunks in the given order. hybrid, if not nil,
// replaces the order of the hybrid search; otherwise the hybrid search returns the same as the lexical one.
type fixedSearcher struct {
	hits    map[string][]string
	hibrido map[string][]string
	err     error
}

func (b fixedSearcher) LexicalSearch(_ context.Context, q search.Query) (search.Page, error) {
	if b.err != nil {
		return search.Page{}, b.err
	}
	return paginaDe(b.hits[q.Text]), nil
}

func (b fixedSearcher) HybridSearch(ctx context.Context, q search.Query) (search.Page, error) {
	if b.hibrido == nil {
		return b.LexicalSearch(ctx, q)
	}
	if b.err != nil {
		return search.Page{}, b.err
	}
	return paginaDe(b.hibrido[q.Text]), nil
}

func paginaDe(ids []string) search.Page {
	var hits []search.Hit
	for _, id := range ids {
		hits = append(hits, search.Hit{ChunkID: id})
	}
	return search.Page{Hits: hits}
}

// memoryStore keeps the judgments in a map.
type memoryStore map[string]map[string]Grade

func (m memoryStore) ClearQuery(_ context.Context, query string) error {
	delete(m, query)
	return nil
}

func (a memoryStore) Set(_ context.Context, j Judgment) error {
	if a[j.Query] == nil {
		a[j.Query] = map[string]Grade{}
	}
	a[j.Query][j.ChunkID] = j.Grade
	return nil
}

func (a memoryStore) Clear(_ context.Context, query, chunkID string) error {
	delete(a[query], chunkID)
	return nil
}

func (a memoryStore) ForQuery(_ context.Context, query string) (map[string]Grade, error) {
	out := map[string]Grade{}
	for k, v := range a[query] {
		out[k] = v
	}
	return out, nil
}

func (a memoryStore) Queries(_ context.Context) ([]string, error) {
	var qs []string
	for q, m := range a {
		if len(m) > 0 {
			qs = append(qs, q)
		}
	}
	sort.Strings(qs)
	return qs, nil
}

func TestReportUsaLosJuiciosYCuentaLoNoJuzgadoComoNoRelevante(t *testing.T) {
	st := memoryStore{}
	// Query "a": result 2 is highly relevant and appears second; 1 is not returned.
	st.Set(t.Context(), Judgment{Query: "a", ChunkID: "c1", Grade: 1})
	st.Set(t.Context(), Judgment{Query: "a", ChunkID: "c2", Grade: 2})
	st.Set(t.Context(), Judgment{Query: "a", ChunkID: "c3", Grade: 0})
	// Query "b" with no judged relevant chunk: it is not evaluable.
	st.Set(t.Context(), Judgment{Query: "b", ChunkID: "x", Grade: 0})

	busq := fixedSearcher{hits: map[string][]string{
		"a": {"c3", "c2", "new"}, // "new" is not judged: counts as 0
		"b": {"x"},
	}}
	results, cmp, err := Report(t.Context(), busq, st, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].Query != "a" || results[1].Query != "b" {
		t.Fatalf("consultas: %+v", results)
	}

	a := results[0]
	if !a.Lexical.Evaluable || a.Judged != 3 || a.Lexical.Score.Unjudged != 1 {
		t.Errorf("consulta a: %+v", a)
	}
	// ranked = [0, 2, 0]; judged = {1, 2, 0}; ideal = [2, 1]
	// DCG = 3/log2(3) = 1.89279; IDCG = 3 + 1/log2(3) = 3.63093; nDCG = 0.52140
	wantNDCG := (3 / math.Log2(3)) / (3 + 1/math.Log2(3))
	if math.Abs(a.Lexical.Score.NDCG-wantNDCG) > 1e-9 {
		t.Errorf("nDCG = %f, want %f", a.Lexical.Score.NDCG, wantNDCG)
	}
	// Judged relevant chunks: c1 and c2. Only c2 is returned, so recall = 1/2.
	if math.Abs(a.Lexical.Score.MRR-0.5) > 1e-9 || math.Abs(a.Lexical.Score.Recall-0.5) > 1e-9 {
		t.Errorf("MRR=%f recall=%f", a.Lexical.Score.MRR, a.Lexical.Score.Recall)
	}

	if results[1].Lexical.Evaluable {
		t.Errorf("query b without relevant chunks must not be evaluable: %+v", results[1])
	}
	if cmp.Lexical.Queries != 1 || math.Abs(cmp.Lexical.NDCG-wantNDCG) > 1e-9 {
		t.Errorf("lexical summary = %+v (only the evaluable query counts)", cmp.Lexical)
	}
	// Without its own hybrid order, both modes match.
	if cmp.Hybrid.Queries != 1 || math.Abs(cmp.Hybrid.NDCG-cmp.Lexical.NDCG) > 1e-9 {
		t.Errorf("without its own hybrid order, hybrid summary = %+v, lexical = %+v", cmp.Hybrid, cmp.Lexical)
	}
}

func TestReportComparaLexicoConHibrido(t *testing.T) {
	st := memoryStore{}
	st.Set(t.Context(), Judgment{Query: "a", ChunkID: "c1", Grade: 2})
	st.Set(t.Context(), Judgment{Query: "a", ChunkID: "c2", Grade: 0})
	// Lexical finds c2 first; hybrid puts c1 (highly relevant) first.
	busq := fixedSearcher{
		hits:    map[string][]string{"a": {"c2", "c1"}},
		hibrido: map[string][]string{"a": {"c1", "c2"}},
	}
	results, cmp, err := Report(t.Context(), busq, st, 10)
	if err != nil {
		t.Fatal(err)
	}
	if results[0].Lexical.Score.MRR != 0.5 || results[0].Hybrid.Score.MRR != 1 {
		t.Errorf("lexical MRR %f, hybrid %f; want 0.5 and 1", results[0].Lexical.Score.MRR, results[0].Hybrid.Score.MRR)
	}
	if cmp.Hybrid.NDCG <= cmp.Lexical.NDCG {
		t.Errorf("hybrid must score higher: lexical %f, hybrid %f", cmp.Lexical.NDCG, cmp.Hybrid.NDCG)
	}
}

func TestReportPropagaErrorDelBuscador(t *testing.T) {
	st := memoryStore{}
	st.Set(t.Context(), Judgment{Query: "a", ChunkID: "c1", Grade: 1})
	if _, _, err := Report(t.Context(), fixedSearcher{err: errors.New("down")}, st, 10); err == nil {
		t.Error("a search failure must reach the caller")
	}
}
