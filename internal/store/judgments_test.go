package store_test

import (
	"testing"

	"github.com/onnasoft/atlas/internal/relevance"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

func TestJudgmentsSetCambiaYBorra(t *testing.T) {
	ctx := t.Context()
	pool := storetest.Pool(t)
	if _, err := pool.Exec(ctx, `TRUNCATE relevance_judgments`); err != nil {
		t.Fatal(err)
	}
	js := store.NewJudgments(pool)

	base := relevance.Judgment{Query: "cache", ChunkID: "c1", DocumentID: "d1", URL: "https://a.org/", Grade: 1}
	if err := js.Set(ctx, base); err != nil {
		t.Fatal(err)
	}
	base.Grade = 2 // changing the grade replaces the row
	if err := js.Set(ctx, base); err != nil {
		t.Fatal(err)
	}
	if err := js.Set(ctx, relevance.Judgment{Query: "cache", ChunkID: "c2", Grade: 0}); err != nil {
		t.Fatal(err)
	}

	grades, err := js.ForQuery(ctx, "cache")
	if err != nil || len(grades) != 2 || grades["c1"] != 2 || grades["c2"] != 0 {
		t.Fatalf("ForQuery = %v, %v", grades, err)
	}
	qs, err := js.Queries(ctx)
	if err != nil || len(qs) != 1 || qs[0] != "cache" {
		t.Fatalf("Queries = %v, %v", qs, err)
	}

	if err := js.Clear(ctx, "cache", "c1"); err != nil {
		t.Fatal(err)
	}
	grades, _ = js.ForQuery(ctx, "cache")
	if _, ok := grades["c1"]; ok || len(grades) != 1 {
		t.Errorf("tras Clear: %v", grades)
	}
}
