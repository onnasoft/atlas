package relevance

import (
	"context"
	"sort"

	"github.com/onnasoft/atlas/internal/search"
)

// Searcher son las búsquedas que se evalúan. *storage.Client las cumple.
type Searcher interface {
	LexicalSearch(ctx context.Context, q search.Query) (search.Page, error)
	HybridSearch(ctx context.Context, q search.Query) (search.Page, error)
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

// Evaluation es el resultado de evaluar una búsqueda sobre una consulta juzgada.
type Evaluation struct {
	Evaluable bool  // false si la consulta no tiene ningún relevante juzgado
	Score     Score // válido solo si Evaluable
}

// QueryResult es la evaluación de una consulta juzgada con la búsqueda léxica y con la híbrida.
type QueryResult struct {
	Query   string
	Judged  int // fragmentos juzgados para la consulta, incluidos los de nota 0
	Lexical Evaluation
	Hybrid  Evaluation
}

// Comparison son los promedios de cada modo sobre las consultas evaluables.
type Comparison struct {
	Lexical Summary
	Hybrid  Summary
}

// Report ejecuta cada consulta juzgada con la búsqueda léxica y con la híbrida, y las compara con sus
// juicios. Los resultados sin juzgar cuentan como no relevantes. k es la profundidad de la evaluación.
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

// evaluate ejecuta una búsqueda sobre la consulta y la compara con los juicios de esa consulta.
func evaluate(ctx context.Context, judgments map[string]Grade, q string, k int,
	buscar func(context.Context, search.Query) (search.Page, error)) (Evaluation, error) {
	page, err := buscar(ctx, search.Query{Text: q, Limit: k})
	if err != nil {
		return Evaluation{}, err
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
	return Evaluation{Evaluable: ok, Score: sc}, nil
}
