package relevance

import (
	"math"
	"testing"
)

func cerca(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestEvaluateOrdenIdeal(t *testing.T) {
	// Los resultados ya vienen en el orden ideal: nDCG = 1, MRR = 1, recall = 1.
	s, ok := Evaluate([]Grade{2, 1, 0}, []Grade{2, 1}, 10)
	if !ok || !cerca(s.NDCG, 1) || !cerca(s.MRR, 1) || !cerca(s.Recall, 1) {
		t.Errorf("orden ideal: %+v ok=%v", s, ok)
	}
}

func TestEvaluateCalculosAMano(t *testing.T) {
	// Resultados: [0, 1, 0, 2]. Juzgados: 2 y 1 (ideal [2, 1]).
	// DCG = (2^1-1)/log2(3) + (2^2-1)/log2(5) = 0.63093 + 1.29204 = 1.92297
	// IDCG = (2^2-1)/log2(2) + (2^1-1)/log2(3) = 3 + 0.63093 = 3.63093
	// nDCG = 0.52960; MRR = 1/2; recall@10 = 2/2 = 1.
	s, ok := Evaluate([]Grade{0, 1, 0, 2}, []Grade{2, 1}, 10)
	if !ok {
		t.Fatal("debe ser evaluable")
	}
	dcg := 1/math.Log2(3) + 3/math.Log2(5)
	idcg := 3 + 1/math.Log2(3)
	if !cerca(s.NDCG, dcg/idcg) {
		t.Errorf("nDCG = %f", s.NDCG)
	}
	if !cerca(s.MRR, 0.5) || !cerca(s.Recall, 1) {
		t.Errorf("MRR=%f recall=%f", s.MRR, s.Recall)
	}
}

func TestEvaluateRecallLimitadoPorK(t *testing.T) {
	// Tres relevantes juzgados, solo uno aparece en los primeros 2.
	s, _ := Evaluate([]Grade{0, 0, 1}, []Grade{1, 1, 1}, 2)
	if !cerca(s.Recall, 0) || !cerca(s.MRR, 0) || s.NDCG != 0 {
		t.Errorf("k=2 no debe contar el tercero: %+v", s)
	}
	s, _ = Evaluate([]Grade{0, 0, 1}, []Grade{1, 1, 1}, 3)
	if !cerca(s.Recall, 1.0/3) {
		t.Errorf("k=3 recall = %f", s.Recall)
	}
}

func TestEvaluateSinRelevantesNoEsEvaluable(t *testing.T) {
	if _, ok := Evaluate([]Grade{0, 0}, []Grade{0, 0}, 10); ok {
		t.Error("una consulta sin relevantes juzgados no debe evaluarse")
	}
	if _, ok := Evaluate([]Grade{0}, nil, 10); ok {
		t.Error("sin juicios no debe evaluarse")
	}
}

func TestEvaluateNoDevuelveRelevantes(t *testing.T) {
	s, ok := Evaluate([]Grade{0, 0, 0}, []Grade{2}, 10)
	if !ok || s.NDCG != 0 || s.MRR != 0 || s.Recall != 0 {
		t.Errorf("ningún relevante devuelto: %+v", s)
	}
}

func TestMeanPromedia(t *testing.T) {
	m := Mean([]Score{{NDCG: 1, MRR: 1, Recall: 1}, {NDCG: 0, MRR: 0.5, Recall: 0}})
	if m.Queries != 2 || !cerca(m.NDCG, 0.5) || !cerca(m.MRR, 0.75) || !cerca(m.Recall, 0.5) {
		t.Errorf("Mean = %+v", m)
	}
	if Mean(nil).Queries != 0 {
		t.Error("sin consultas, el promedio es vacío")
	}
}
