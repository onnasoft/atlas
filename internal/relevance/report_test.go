package relevance

import (
	"context"
	"errors"
	"math"
	"sort"
	"testing"

	"github.com/onnasoft/atlas/internal/search"
)

// buscadorFijo devuelve, para cada consulta, los fragmentos en el orden dado. hibrido, si no es nil,
// reemplaza el orden de la búsqueda híbrida; si no, la híbrida devuelve lo mismo que la léxica.
type buscadorFijo struct {
	hits    map[string][]string
	hibrido map[string][]string
	err     error
}

func (b buscadorFijo) LexicalSearch(_ context.Context, q search.Query) (search.Page, error) {
	if b.err != nil {
		return search.Page{}, b.err
	}
	return paginaDe(b.hits[q.Text]), nil
}

func (b buscadorFijo) HybridSearch(ctx context.Context, q search.Query) (search.Page, error) {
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

// almacenMemoria guarda los juicios en un mapa.
type almacenMemoria map[string]map[string]Grade

func (a almacenMemoria) Set(_ context.Context, j Judgment) error {
	if a[j.Query] == nil {
		a[j.Query] = map[string]Grade{}
	}
	a[j.Query][j.ChunkID] = j.Grade
	return nil
}

func (a almacenMemoria) Clear(_ context.Context, query, chunkID string) error {
	delete(a[query], chunkID)
	return nil
}

func (a almacenMemoria) ForQuery(_ context.Context, query string) (map[string]Grade, error) {
	out := map[string]Grade{}
	for k, v := range a[query] {
		out[k] = v
	}
	return out, nil
}

func (a almacenMemoria) Queries(_ context.Context) ([]string, error) {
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
	st := almacenMemoria{}
	// Consulta "a": el resultado 2 es muy relevante y aparece segundo; el 1 no se devuelve.
	st.Set(t.Context(), Judgment{Query: "a", ChunkID: "c1", Grade: 1})
	st.Set(t.Context(), Judgment{Query: "a", ChunkID: "c2", Grade: 2})
	st.Set(t.Context(), Judgment{Query: "a", ChunkID: "c3", Grade: 0})
	// Consulta "b" sin ningún relevante juzgado: no es evaluable.
	st.Set(t.Context(), Judgment{Query: "b", ChunkID: "x", Grade: 0})

	busq := buscadorFijo{hits: map[string][]string{
		"a": {"c3", "c2", "nuevo"}, // "nuevo" no está juzgado: cuenta como 0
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
		t.Errorf("nDCG = %f, quiero %f", a.Lexical.Score.NDCG, wantNDCG)
	}
	// Relevantes juzgados: c1 y c2. Solo c2 se devuelve, así que recall = 1/2.
	if math.Abs(a.Lexical.Score.MRR-0.5) > 1e-9 || math.Abs(a.Lexical.Score.Recall-0.5) > 1e-9 {
		t.Errorf("MRR=%f recall=%f", a.Lexical.Score.MRR, a.Lexical.Score.Recall)
	}

	if results[1].Lexical.Evaluable {
		t.Errorf("consulta b sin relevantes no debe ser evaluable: %+v", results[1])
	}
	if cmp.Lexical.Queries != 1 || math.Abs(cmp.Lexical.NDCG-wantNDCG) > 1e-9 {
		t.Errorf("resumen léxico = %+v (solo cuenta la consulta evaluable)", cmp.Lexical)
	}
	// Sin orden híbrido propio, ambos modos coinciden.
	if cmp.Hybrid.Queries != 1 || math.Abs(cmp.Hybrid.NDCG-cmp.Lexical.NDCG) > 1e-9 {
		t.Errorf("sin orden híbrido propio, resumen híbrido = %+v, léxico = %+v", cmp.Hybrid, cmp.Lexical)
	}
}

func TestReportComparaLexicoConHibrido(t *testing.T) {
	st := almacenMemoria{}
	st.Set(t.Context(), Judgment{Query: "a", ChunkID: "c1", Grade: 2})
	st.Set(t.Context(), Judgment{Query: "a", ChunkID: "c2", Grade: 0})
	// Léxico encuentra c2 primero; híbrido pone c1 (muy relevante) primero.
	busq := buscadorFijo{
		hits:    map[string][]string{"a": {"c2", "c1"}},
		hibrido: map[string][]string{"a": {"c1", "c2"}},
	}
	results, cmp, err := Report(t.Context(), busq, st, 10)
	if err != nil {
		t.Fatal(err)
	}
	if results[0].Lexical.Score.MRR != 0.5 || results[0].Hybrid.Score.MRR != 1 {
		t.Errorf("MRR léxico %f, híbrido %f; quiero 0.5 y 1", results[0].Lexical.Score.MRR, results[0].Hybrid.Score.MRR)
	}
	if cmp.Hybrid.NDCG <= cmp.Lexical.NDCG {
		t.Errorf("el híbrido debe puntuar más alto: léxico %f, híbrido %f", cmp.Lexical.NDCG, cmp.Hybrid.NDCG)
	}
}

func TestReportPropagaErrorDelBuscador(t *testing.T) {
	st := almacenMemoria{}
	st.Set(t.Context(), Judgment{Query: "a", ChunkID: "c1", Grade: 1})
	if _, _, err := Report(t.Context(), buscadorFijo{err: errors.New("caído")}, st, 10); err == nil {
		t.Error("un fallo de la búsqueda debe llegar al llamador")
	}
}
