// Package relevance mide la calidad de la búsqueda con juicios de relevancia hechos por personas.
//
// Un juicio asigna a un fragmento que devolvió una consulta una nota: 0 (no relevante), 1 (relevante)
// o 2 (muy relevante). Con esas notas se calculan tres métricas por consulta:
//   - nDCG@k: qué tan cerca del orden ideal quedaron los resultados, con más peso a los muy relevantes.
//   - MRR: 1 dividido entre la posición del primer resultado relevante.
//   - Recall@k: qué fracción de los relevantes juzgados aparece en los primeros k.
//
// Un fragmento que la búsqueda devuelve y que nadie juzgó cuenta como no relevante, y se reporta aparte.
package relevance

import (
	"math"
	"sort"
)

// Grade es la nota de relevancia: 0, 1 o 2.
type Grade = int

// MaxGrade es la nota más alta.
const MaxGrade Grade = 2

// Score son las métricas de una consulta.
type Score struct {
	NDCG     float64
	MRR      float64
	Recall   float64
	Unjudged int // resultados que la búsqueda devolvió y no se juzgaron
}

// Evaluate calcula las métricas de una consulta. ranked son las notas de los resultados en el orden
// que devolvió la búsqueda (0 para los no juzgados); judged son las notas de todos los juzgados de la
// consulta, aunque no aparezcan en ranked; k es la profundidad de la evaluación.
// ok es false si la consulta no tiene ningún relevante juzgado: nDCG y recall no están definidos.
func Evaluate(ranked []Grade, judged []Grade, k int) (s Score, ok bool) {
	if k < 1 {
		k = 1
	}
	top := ranked
	if len(top) > k {
		top = top[:k]
	}

	ideal := make([]Grade, 0, len(judged))
	relevantJudged := 0
	for _, g := range judged {
		if g > 0 {
			ideal = append(ideal, g)
			relevantJudged++
		}
	}
	if relevantJudged == 0 {
		return s, false
	}
	sort.Sort(sort.Reverse(sort.IntSlice(ideal)))

	dcg := dcgOf(top)
	idcg := dcgOf(ideal[:min(k, len(ideal))])
	if idcg > 0 {
		s.NDCG = dcg / idcg
	}

	found := 0
	for i, g := range top {
		if g > 0 {
			if found == 0 {
				s.MRR = 1 / float64(i+1)
			}
			found++
		}
	}
	s.Recall = float64(found) / float64(relevantJudged)
	return s, true
}

// dcgOf suma (2^g − 1) / log2(posición + 1) para cada nota.
func dcgOf(grades []Grade) float64 {
	var sum float64
	for i, g := range grades {
		if g > 0 {
			sum += (math.Pow(2, float64(g)) - 1) / math.Log2(float64(i)+2)
		}
	}
	return sum
}

// Summary es el promedio de las métricas sobre un conjunto de consultas juzgadas.
type Summary struct {
	Queries int
	NDCG    float64
	MRR     float64
	Recall  float64
}

// Mean promedia los puntajes válidos (las consultas sin relevantes juzgados no entran).
func Mean(scores []Score) Summary {
	var s Summary
	for _, sc := range scores {
		s.Queries++
		s.NDCG += sc.NDCG
		s.MRR += sc.MRR
		s.Recall += sc.Recall
	}
	if s.Queries > 0 {
		n := float64(s.Queries)
		s.NDCG /= n
		s.MRR /= n
		s.Recall /= n
	}
	return s
}
