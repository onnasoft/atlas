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

	base := relevance.Judgment{Query: "caché", ChunkID: "c1", DocumentID: "d1", URL: "https://a.org/", Grade: 1}
	if err := js.Set(ctx, base); err != nil {
		t.Fatal(err)
	}
	base.Grade = 2 // cambiar la nota reemplaza la fila
	if err := js.Set(ctx, base); err != nil {
		t.Fatal(err)
	}
	if err := js.Set(ctx, relevance.Judgment{Query: "caché", ChunkID: "c2", Grade: 0}); err != nil {
		t.Fatal(err)
	}

	notas, err := js.ForQuery(ctx, "caché")
	if err != nil || len(notas) != 2 || notas["c1"] != 2 || notas["c2"] != 0 {
		t.Fatalf("ForQuery = %v, %v", notas, err)
	}
	qs, err := js.Queries(ctx)
	if err != nil || len(qs) != 1 || qs[0] != "caché" {
		t.Fatalf("Queries = %v, %v", qs, err)
	}

	if err := js.Clear(ctx, "caché", "c1"); err != nil {
		t.Fatal(err)
	}
	notas, _ = js.ForQuery(ctx, "caché")
	if _, ok := notas["c1"]; ok || len(notas) != 1 {
		t.Errorf("tras Clear: %v", notas)
	}
}
