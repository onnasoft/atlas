package handlers

import (
	"testing"

	"github.com/onnasoft/atlas/internal/assistant"
)

// "Take next query" stays in the language being listed, and in the query's own language otherwise.
func TestNextQueryStaysInTheSameLanguage(t *testing.T) {
	cands := []assistant.Stored{
		{Candidate: assistant.Candidate{Query: "es one", Language: "es"}, Status: "candidate"},
		{Candidate: assistant.Candidate{Query: "en one", Language: "en"}, Status: "candidate"},
		{Candidate: assistant.Candidate{Query: "es two", Language: "es"}, Status: "candidate"},
	}
	if _, _, next := focusFor(cands, "es one", "es"); next != "es two" {
		t.Errorf("next with Spanish listed = %q, want es two", next)
	}
	if _, _, next := focusFor(cands, "es one", ""); next != "es two" {
		t.Errorf("next with every language listed = %q, want the Spanish es two", next)
	}
	cands[2].Evaluated = true
	if _, _, next := focusFor(cands, "es one", "es"); next != "" {
		t.Errorf("no pending Spanish query left, next = %q", next)
	}
}
