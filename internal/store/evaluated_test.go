package store_test

import (
	"testing"

	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

func TestSetEvaluatedKeepsTheStatus(t *testing.T) {
	ctx := t.Context()
	pool := storetest.Pool(t)
	if _, err := pool.Exec(ctx, `INSERT INTO candidate_queries (query, language, rationale, document_ids, status, model)
		VALUES ('cache', 'en', 'why', ARRAY['d1'], 'approved', 'm')`); err != nil {
		t.Fatal(err)
	}
	cq := store.NewCandidateQueries(pool)

	found, err := cq.SetEvaluated(ctx, "cache", true)
	if err != nil || !found {
		t.Fatalf("found %v, err %v", found, err)
	}
	list, err := cq.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !list[0].Evaluated || list[0].Status != "approved" {
		t.Errorf("list = %+v; closing must keep the status approved", list)
	}

	if found, _ := cq.SetEvaluated(ctx, "missing", true); found {
		t.Error("an unknown query must not be found")
	}
	if _, err := cq.SetEvaluated(ctx, "cache", false); err != nil {
		t.Fatal(err)
	}
	list, _ = cq.List(ctx)
	if list[0].Evaluated {
		t.Error("reopening must clear the mark")
	}
}
