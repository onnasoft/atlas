package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/onnasoft/atlas/internal/relevance"
)

// Judgments implementa relevance.Store sobre PostgreSQL.
type Judgments struct {
	pool *pgxpool.Pool
}

// NewJudgments creates the judgment store on a pool already migrated with Open.
func NewJudgments(pool *pgxpool.Pool) *Judgments {
	return &Judgments{pool: pool}
}

var _ relevance.Store = (*Judgments)(nil)

// Set stores or changes the grade of a chunk for a query.
func (j *Judgments) Set(ctx context.Context, jd relevance.Judgment) error {
	_, err := j.pool.Exec(ctx, `
		INSERT INTO relevance_judgments (query, chunk_id, document_id, url, grade, updated_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (query, chunk_id) DO UPDATE
		   SET grade = excluded.grade, document_id = excluded.document_id,
		       url = excluded.url, updated_at = now()`,
		jd.Query, jd.ChunkID, jd.DocumentID, jd.URL, jd.Grade)
	return err
}

// Clear removes the judgment: the chunk becomes unjudged again.
func (j *Judgments) Clear(ctx context.Context, query, chunkID string) error {
	_, err := j.pool.Exec(ctx,
		`DELETE FROM relevance_judgments WHERE query = $1 AND chunk_id = $2`, query, chunkID)
	return err
}

// ClearQuery removes every judgment of a query.
func (j *Judgments) ClearQuery(ctx context.Context, query string) error {
	_, err := j.pool.Exec(ctx, `DELETE FROM relevance_judgments WHERE query = $1`, query)
	return err
}

// ForQuery returns the grades of a query by chunk id.
func (j *Judgments) ForQuery(ctx context.Context, query string) (map[string]relevance.Grade, error) {
	rows, err := j.pool.Query(ctx,
		`SELECT chunk_id, grade FROM relevance_judgments WHERE query = $1`, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]relevance.Grade{}
	for rows.Next() {
		var id string
		var g int
		if err := rows.Scan(&id, &g); err != nil {
			return nil, err
		}
		out[id] = g
	}
	return out, rows.Err()
}

// Queries returns the queries with at least one judgment, in order.
func (j *Judgments) Queries(ctx context.Context) ([]string, error) {
	rows, err := j.pool.Query(ctx, `SELECT DISTINCT query FROM relevance_judgments ORDER BY query`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var q string
		if err := rows.Scan(&q); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}
