package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/onnasoft/atlas/internal/assistant"
)

// CandidateQueries stores the queries proposed by the assistant in PostgreSQL.
type CandidateQueries struct {
	pool *pgxpool.Pool
}

// NewCandidateQueries creates the store on a pool already migrated with Open.
func NewCandidateQueries(pool *pgxpool.Pool) *CandidateQueries {
	return &CandidateQueries{pool: pool}
}

// Add stores the candidates that are not already present, matching by query text. It returns how many
// were new. Queries that already exist keep their status and their first proposal, so a person's
// decision is never overwritten by generating again.
func (c *CandidateQueries) Add(ctx context.Context, model string, cands []assistant.Candidate) (int, error) {
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after Commit

	added := 0
	for _, cand := range cands {
		tag, err := tx.Exec(ctx, `
			INSERT INTO candidate_queries (query, language, rationale, document_ids, model)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (query) DO NOTHING`,
			cand.Query, cand.Language, cand.Rationale, cand.DocumentIDs, model)
		if err != nil {
			return 0, err
		}
		added += int(tag.RowsAffected())
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return added, nil
}

// List returns every candidate query with its status, in the order they were proposed.
func (c *CandidateQueries) List(ctx context.Context) ([]assistant.Stored, error) {
	rows, err := c.pool.Query(ctx, `
		SELECT query, language, rationale, document_ids, status, evaluated_at IS NOT NULL
		FROM candidate_queries
		ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []assistant.Stored
	for rows.Next() {
		var s assistant.Stored
		if err := rows.Scan(&s.Query, &s.Language, &s.Rationale, &s.DocumentIDs, &s.Status, &s.Evaluated); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SetEvaluated marks a query as closed, or reopens it. The second result is false if there is no such query.
func (c *CandidateQueries) SetEvaluated(ctx context.Context, query string, evaluated bool) (bool, error) {
	tag, err := c.pool.Exec(ctx,
		`UPDATE candidate_queries SET evaluated_at = CASE WHEN $2 THEN now() ELSE NULL END WHERE query = $1`,
		query, evaluated)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// SetStatus changes the status of the candidate with that query and returns its updated row. The second
// result is false if there is no such query.
func (c *CandidateQueries) SetStatus(ctx context.Context, query, status string) (assistant.Stored, bool, error) {
	var s assistant.Stored
	err := c.pool.QueryRow(ctx, `
		UPDATE candidate_queries SET status = $2 WHERE query = $1
		RETURNING query, language, rationale, document_ids, status, evaluated_at IS NOT NULL`, query, status).
		Scan(&s.Query, &s.Language, &s.Rationale, &s.DocumentIDs, &s.Status, &s.Evaluated)
	if errors.Is(err, pgx.ErrNoRows) {
		return assistant.Stored{}, false, nil
	}
	if err != nil {
		return assistant.Stored{}, false, err
	}
	return s, true, nil
}
