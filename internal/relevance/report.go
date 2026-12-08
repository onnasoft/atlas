package relevance

import (
	"context"
	"sort"

	"github.com/onnasoft/atlas/internal/search"
)

// Searcher es la búsqueda léxica que se evalúa. *storage.Client la cumple.
type Searcher interface {
	LexicalSearch(ctx context.Context, q search.Query) (search.Page, error)
}

// Judgment es la nota de un fragmento para una consulta. URL y DocumentID se guardan para mostrarlos.
type Judgment struct {
	Query      string
	ChunkID    string
	DocumentID string
	URL        string
	Grade      Grade
}

// Store guarda los juicios.
type Store interface {
	Set(ctx context.Context, j Judgment) error
	Clear(ctx context.Context, query, chunkID string) error
	// ForQuery devuelve la nota de cada fragmento juzgado para la consulta, por id de fragmento.
	ForQuery(ctx context.Context, query string) (map[string]Grade, error)
	// Queries devuelve las consultas que tienen al menos un juicio, ordenadas.
	Queries(ctx context.Context) ([]string, error)
}

// QueryResult es la evaluación de una consulta juzgada con la búsqueda actual.
type QueryResult struct {
	Query     string
	Judged    int   // fragmentos juzgados para la consulta, incluidos los de nota 0
	Evaluable bool  // false si la consulta no tiene ningún relevante juzgado
	Score     Score // válido solo si Evaluable
}

// Report ejecuta cada consulta juzgada con la búsqueda actual y la compara con sus juicios.
// Los resultados sin juzgar cuentan como no relevantes. k es la profundidad de la evaluación.
func Report(ctx context.Context, s Searcher, st Store, k int) ([]QueryResult, Summary, error) {
	queries, err := st.Queries(ctx)
	if err != nil {
		return nil, Summary{}, err
	}
	results := make([]QueryResult, 0, len(queries))
	var scores []Score
	for _, q := range queries {
		judgments, err := st.ForQuery(ctx, q)
		if err != nil {
			return nil, Summary{}, err
		}
		page, err := s.LexicalSearch(ctx, search.Query{Text: q, Limit: k})
		if err != nil {
			return nil, Summary{}, err
		}
		ranked := make([]Grade, len(page.Hits))
		for i, h := range page.Hits {
			ranked[i] = judgments[h.ChunkID] // 0 si no está juzgado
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
		results = append(results, QueryResult{Query: q, Judged: len(judgments), Evaluable: ok, Score: sc})
		if ok {
			scores = append(scores, sc)
		}
	}
	sort.SliceStable(results, func(i, j int) bool { return results[i].Query < results[j].Query })
	return results, Mean(scores), nil
}
