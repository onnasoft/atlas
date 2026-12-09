package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// languageName is the name the model should write in, for the codes the index uses.
func languageName(code string) string {
	names := map[string]string{"en": "English", "es": "Spanish", "fr": "French", "de": "German", "pt": "Portuguese",
		"it": "Italian", "ja": "Japanese", "zh": "Chinese", "ko": "Korean", "ru": "Russian"}
	if n, ok := names[code]; ok {
		return n
	}
	return code
}

// MaxExcerpt is the number of characters of each sample document sent to the model.
const MaxExcerpt = 1500

// MaxQueryLength is the longest query accepted, in characters.
const MaxQueryLength = 200

// Sample is a document shown to the model so it can propose queries for it.
type Sample struct {
	ID       string
	URL      string
	Title    string
	Language string
	Excerpt  string
}

// Candidate is a proposed evaluation query. DocumentIDs are the samples the model thinks should answer it.
type Candidate struct {
	Query       string
	Language    string
	Rationale   string
	DocumentIDs []string
}

const systemPrompt = `You design evaluation queries for a search engine over public web documents.
Given sample documents, propose the queries a real user would type into a search box to find them.
Each query must be short: two to four words, the way people search, never a full sentence and never a list
of many topics at once. Do not copy phrases from the documents, and do not repeat a query with small changes.
Write every query in the language you are asked for, even when the sample documents are in other languages.
Reply only with a JSON array, with no prose and
no code fences.`

// Propose asks the model for up to want queries in language for the samples and returns the ones that are
// valid: the query is not empty and is not too long, the query is not a duplicate, and it points only at
// samples that were sent. Invalid entries are dropped. It fails if none remain.
func Propose(ctx context.Context, m Model, samples []Sample, want int, language string) ([]Candidate, error) {
	if len(samples) == 0 {
		return nil, errors.New("there are no sample documents")
	}
	if want < 1 {
		return nil, errors.New("want must be at least 1")
	}
	if language == "" {
		return nil, errors.New("the language of the queries is required")
	}
	raw, err := m.Complete(ctx, systemPrompt, userPrompt(samples, want, language))
	if err != nil {
		return nil, err
	}
	candidates, err := parse(raw, samples, want, language)
	if err != nil {
		return nil, err
	}
	return candidates, nil
}

func userPrompt(samples []Sample, want int, language string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Propose up to %d queries written in %s (code %q). Each element of the array is an object with these fields:\n", want, languageName(language), language)
	b.WriteString(`- "query": the search text, two to four words, in ` + languageName(language) + ` (string)` + "\n")
	fmt.Fprintf(&b, "- \"language\": always %q (string)\n", language)
	b.WriteString(`- "rationale": why this query matters, in one short sentence (string)` + "\n")
	b.WriteString(`- "document_ids": the ids of the sample documents that should answer it (array of strings)` + "\n\n")
	b.WriteString("Sample documents:\n")
	for _, s := range samples {
		excerpt := s.Excerpt
		if utf8.RuneCountInString(excerpt) > MaxExcerpt {
			excerpt = string([]rune(excerpt)[:MaxExcerpt])
		}
		fmt.Fprintf(&b, "\n- id: %s\n  url: %s\n  title: %s\n  language: %s\n  excerpt: %s\n",
			s.ID, s.URL, s.Title, s.Language, excerpt)
	}
	return b.String()
}

// parse reads the model's answer. It tolerates code fences and text around the array, but the array
// itself must be valid JSON.
func parse(raw string, samples []Sample, want int, language string) ([]Candidate, error) {
	start := strings.Index(raw, "[")
	end := strings.LastIndex(raw, "]")
	if start < 0 || end < start {
		return nil, errors.New("the model did not return a JSON array")
	}
	var items []struct {
		Query       string   `json:"query"`
		Language    string   `json:"language"`
		Rationale   string   `json:"rationale"`
		DocumentIDs []string `json:"document_ids"`
	}
	if err := json.Unmarshal([]byte(raw[start:end+1]), &items); err != nil {
		return nil, fmt.Errorf("the model's array is not valid JSON: %w", err)
	}

	known := make(map[string]bool, len(samples))
	for _, s := range samples {
		known[s.ID] = true
	}
	seen := make(map[string]bool)
	var out []Candidate
	for _, it := range items {
		if len(out) == want {
			break
		}
		query := strings.TrimSpace(it.Query)
		if query == "" || utf8.RuneCountInString(query) > MaxQueryLength {
			continue
		}
		key := strings.ToLower(query)
		if seen[key] {
			continue
		}
		var ids []string
		for _, id := range it.DocumentIDs {
			if known[id] {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		seen[key] = true
		out = append(out, Candidate{
			Query:       query,
			Language:    language,
			Rationale:   strings.TrimSpace(it.Rationale),
			DocumentIDs: ids,
		})
	}
	if len(out) == 0 {
		return nil, errors.New("the model returned no valid queries")
	}
	return out, nil
}
