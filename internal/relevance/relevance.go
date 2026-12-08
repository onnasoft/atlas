// Package relevance measures search quality with relevance judgments made by people.
//
// A judgment gives a chunk returned by a query a grade: 0 (not relevant), 1 (relevant)
// or 2 (highly relevant). With those grades three metrics are computed per query:
//   - nDCG@k: how close the results are to the ideal order, giving more weight to highly relevant ones.
//   - MRR: 1 divided by the position of the first relevant result.
//   - Recall@k: what fraction of the judged relevant chunks appears in the first k.
//
// A chunk the search returns and that nobody judged counts as not relevant, and is reported separately.
package relevance

import (
	"math"
	"sort"
)

// Grade is the relevance grade: 0, 1 or 2.
type Grade = int

// MaxGrade is the highest grade.
const MaxGrade Grade = 2

// Score holds the metrics of a query.
type Score struct {
	NDCG     float64
	MRR      float64
	Recall   float64
	Unjudged int // results the search returned that were not judged
}

// Evaluate computes the metrics of a query. ranked are the grades of the results in the order
// the search returned (0 for unjudged ones); judged are the grades of all the judged chunks of the
// query, even if they do not appear in ranked; k is the depth of the evaluation.
// ok is false if the query has no judged relevant chunk: nDCG and recall are not defined.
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

// dcgOf sums (2^g − 1) / log2(position + 1) for each grade.
func dcgOf(grades []Grade) float64 {
	var sum float64
	for i, g := range grades {
		if g > 0 {
			sum += (math.Pow(2, float64(g)) - 1) / math.Log2(float64(i)+2)
		}
	}
	return sum
}

// Summary is the average of the metrics over a set of judged queries.
type Summary struct {
	Queries int
	NDCG    float64
	MRR     float64
	Recall  float64
}

// Mean averages the valid scores (queries without judged relevant chunks are left out).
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
