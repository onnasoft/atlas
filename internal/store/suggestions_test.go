package store_test

import (
	"testing"

	"github.com/onnasoft/atlas/internal/assistant"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

func TestSuggestionsReplaceAndStayApartFromJudgments(t *testing.T) {
	ctx := t.Context()
	pool := storetest.Pool(t)
	ss := store.NewSuggestions(pool)

	if err := ss.SaveSuggestions(ctx, "cache", "m1", []assistant.Suggestion{{ChunkID: "c1", Grade: 1, Reason: "first"}}); err != nil {
		t.Fatal(err)
	}
	if err := ss.SaveSuggestions(ctx, "cache", "m2", []assistant.Suggestion{{ChunkID: "c1", Grade: 2, Reason: "second"}}); err != nil {
		t.Fatal(err)
	}

	got, err := ss.Suggestions(ctx, "cache")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["c1"].Grade != 2 || got["c1"].Reason != "second" {
		t.Errorf("suggestions = %+v; a new suggestion must replace the previous one", got)
	}

	var judgments int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM relevance_judgments`).Scan(&judgments); err != nil {
		t.Fatal(err)
	}
	if judgments != 0 {
		t.Errorf("suggestions wrote %d relevance judgments; they must never count as judgments", judgments)
	}
}

func TestRejectedSuggestionStaysRejectedAfterRegeneration(t *testing.T) {
	ctx := t.Context()
	pool := storetest.Pool(t)
	ss := store.NewSuggestions(pool)

	if err := ss.SaveSuggestions(ctx, "cache", "m1", []assistant.Suggestion{{ChunkID: "c1", Grade: 1, Reason: "first"}}); err != nil {
		t.Fatal(err)
	}
	if err := ss.Reject(ctx, "cache", "c1"); err != nil {
		t.Fatal(err)
	}
	if err := ss.SaveSuggestions(ctx, "cache", "m2", []assistant.Suggestion{{ChunkID: "c1", Grade: 2, Reason: "second"}}); err != nil {
		t.Fatal(err)
	}
	got, err := ss.Suggestions(ctx, "cache")
	if err != nil {
		t.Fatal(err)
	}
	if !got["c1"].Rejected {
		t.Errorf("suggestion = %+v; a regenerated suggestion must keep the rejection", got["c1"])
	}
}
