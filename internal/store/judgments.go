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

// NewJudgments crea el almacén de juicios sobre un pool ya migrado con Open.
func NewJudgments(pool *pgxpool.Pool) *Judgments {
	return &Judgments{pool: pool}
}

var _ relevance.Store = (*Judgments)(nil)

// Set guarda o cambia la nota de un fragmento para una consulta.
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

// Clear quita el juicio: el fragmento vuelve a estar sin juzgar.
func (j *Judgments) Clear(ctx context.Context, query, chunkID string) error {
	_, err := j.pool.Exec(ctx,
		`DELETE FROM relevance_judgments WHERE query = $1 AND chunk_id = $2`, query, chunkID)
	return err
}

// ForQuery devuelve las notas de una consulta por id de fragmento.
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

// Queries devuelve las consultas con al menos un juicio, en orden.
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
