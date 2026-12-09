package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/onnasoft/atlas/internal/assistant"
)

// Suggestions stores the grades the assistant proposes. They are kept apart from relevance judgments.
type Suggestions struct {
	pool *pgxpool.Pool
}

// NewSuggestions creates the store on a pool already migrated with Open.
func NewSuggestions(pool *pgxpool.Pool) *Suggestions {
	return &Suggestions{pool: pool}
}

var _ assistant.SuggestionStore = (*Suggestions)(nil)

// SaveSuggestions stores the suggestions for a query. A new suggestion for the same result replaces the
// previous one.
func (s *Suggestions) SaveSuggestions(ctx context.Context, query, model string, sugg []assistant.Suggestion) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit

	for _, g := range sugg {
		if _, err := tx.Exec(ctx, `
			INSERT INTO ai_suggestions (query, chunk_id, grade, reason, model, created_at)
			VALUES ($1, $2, $3, $4, $5, now())
			ON CONFLICT (query, chunk_id) DO UPDATE
			   SET grade = excluded.grade, reason = excluded.reason,
			       model = excluded.model, created_at = now()`,
			query, g.ChunkID, g.Grade, g.Reason, model); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ClearQuery removes every suggestion of a query, rejected ones included.
func (s *Suggestions) ClearQuery(ctx context.Context, query string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM ai_suggestions WHERE query = $1`, query)
	return err
}

// Reject marks the suggestion for a result as rejected. A later SaveSuggestions keeps the mark.
func (s *Suggestions) Reject(ctx context.Context, query, chunkID string) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE ai_suggestions SET rejected = TRUE WHERE query = $1 AND chunk_id = $2`, query, chunkID)
	return err
}

// Suggestions returns the suggestions for a query, by chunk id, including rejected ones.
func (s *Suggestions) Suggestions(ctx context.Context, query string) (map[string]assistant.Suggestion, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT chunk_id, grade, reason, rejected FROM ai_suggestions WHERE query = $1`, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]assistant.Suggestion{}
	for rows.Next() {
		var g assistant.Suggestion
		if err := rows.Scan(&g.ChunkID, &g.Grade, &g.Reason, &g.Rejected); err != nil {
			return nil, err
		}
		out[g.ChunkID] = g
	}
	return out, rows.Err()
}
