package store_test

import (
	"testing"

	"github.com/onnasoft/atlas/internal/assistant"
	"github.com/onnasoft/atlas/internal/relevance"
	"github.com/onnasoft/atlas/internal/store"
	"github.com/onnasoft/atlas/internal/storetest"
)

func TestClearQueryRemovesOnlyThatQuery(t *testing.T) {
	ctx := t.Context()
	pool := storetest.Pool(t)
	judgments := store.NewJudgments(pool)
	suggestions := store.NewSuggestions(pool)

	for _, q := range []string{"cache", "other"} {
		if err := judgments.Set(ctx, relevance.Judgment{Query: q, ChunkID: "c1", DocumentID: "d1", URL: "https://a.org", Grade: 2}); err != nil {
			t.Fatal(err)
		}
		if err := suggestions.SaveSuggestions(ctx, q, "m", []assistant.Suggestion{{ChunkID: "c1", Grade: 1}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := judgments.ClearQuery(ctx, "cache"); err != nil {
		t.Fatal(err)
	}
	if err := suggestions.ClearQuery(ctx, "cache"); err != nil {
		t.Fatal(err)
	}

	if got, _ := judgments.ForQuery(ctx, "cache"); len(got) != 0 {
		t.Errorf("judgments of cache = %v, want none", got)
	}
	if got, _ := suggestions.Suggestions(ctx, "cache"); len(got) != 0 {
		t.Errorf("suggestions of cache = %v, want none", got)
	}
	if got, _ := judgments.ForQuery(ctx, "other"); len(got) != 1 {
		t.Errorf("judgments of other = %v, want one", got)
	}
	if got, _ := suggestions.Suggestions(ctx, "other"); len(got) != 1 {
		t.Errorf("suggestions of other = %v, want one", got)
	}
}
