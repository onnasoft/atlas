package store_test

import (
	"testing"

	"github.com/onnasoft/atlas/internal/assistant"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

func TestCandidateQueriesAddIgnoresExistingQueries(t *testing.T) {
	ctx := t.Context()
	pool := storetest.Pool(t)
	cq := store.NewCandidateQueries(pool)

	first := []assistant.Candidate{
		{Query: "http cache", Language: "en", Rationale: "core", DocumentIDs: []string{"d1"}},
		{Query: "caché http", Language: "es", Rationale: "spanish", DocumentIDs: []string{"d2"}},
	}
	added, err := cq.Add(ctx, "model-a", first)
	if err != nil {
		t.Fatal(err)
	}
	if added != 2 {
		t.Fatalf("added = %d, want 2", added)
	}

	// Generating again with one repeated query and one new query adds only the new one.
	again := []assistant.Candidate{
		{Query: "http cache", Language: "en", Rationale: "different text", DocumentIDs: []string{"d9"}},
		{Query: "etag validation", Language: "en", Rationale: "new", DocumentIDs: []string{"d1"}},
	}
	added, err = cq.Add(ctx, "model-b", again)
	if err != nil {
		t.Fatal(err)
	}
	if added != 1 {
		t.Errorf("added = %d, want 1", added)
	}

	var total int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM candidate_queries`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != 3 {
		t.Errorf("rows = %d, want 3", total)
	}
	var rationale, model string
	if err := pool.QueryRow(ctx, `SELECT rationale, model FROM candidate_queries WHERE query = 'http cache'`).Scan(&rationale, &model); err != nil {
		t.Fatal(err)
	}
	if rationale != "core" || model != "model-a" {
		t.Errorf("the first proposal was overwritten: rationale %q, model %q", rationale, model)
	}
}

func TestCandidateQueriesRejectInvalidStatus(t *testing.T) {
	ctx := t.Context()
	pool := storetest.Pool(t)
	_, err := pool.Exec(ctx, `INSERT INTO candidate_queries (query, model, status) VALUES ('x', 'm', 'maybe')`)
	if err == nil {
		t.Error("a status outside candidate, approved or rejected must be refused")
	}
}

func TestCandidateQueriesListAndSetStatus(t *testing.T) {
	ctx := t.Context()
	pool := storetest.Pool(t)
	cq := store.NewCandidateQueries(pool)
	if _, err := cq.Add(ctx, "m", []assistant.Candidate{
		{Query: "first", Language: "en", Rationale: "r1", DocumentIDs: []string{"d1"}},
		{Query: "second", Language: "es", Rationale: "r2", DocumentIDs: []string{"d2"}},
	}); err != nil {
		t.Fatal(err)
	}

	got, found, err := cq.SetStatus(ctx, "second", "approved")
	if err != nil || !found {
		t.Fatalf("SetStatus: found %v, err %v", found, err)
	}
	if got.Query != "second" || got.Status != "approved" || len(got.DocumentIDs) != 1 || got.DocumentIDs[0] != "d2" {
		t.Errorf("SetStatus returned %+v", got)
	}
	if _, found, err := cq.SetStatus(ctx, "missing", "approved"); err != nil || found {
		t.Errorf("missing query: found %v, err %v", found, err)
	}

	list, err := cq.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Query != "first" || list[0].Status != "candidate" || list[1].Status != "approved" {
		t.Errorf("List = %+v", list)
	}
}
