package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Reports keeps the last relevance report, as the JSON the page renders.
type Reports struct {
	pool *pgxpool.Pool
}

// NewReports returns the report store.
func NewReports(pool *pgxpool.Pool) *Reports {
	return &Reports{pool: pool}
}

// Save replaces the saved report.
func (r *Reports) Save(ctx context.Context, payload []byte) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO relevance_reports (id, payload, computed_at) VALUES (1, $1, now())
		ON CONFLICT (id) DO UPDATE SET payload = EXCLUDED.payload, computed_at = EXCLUDED.computed_at`, payload)
	return err
}

// Load returns the saved report and when it was computed. found is false if none was saved yet.
func (r *Reports) Load(ctx context.Context) (payload []byte, computedAt time.Time, found bool, err error) {
	err = r.pool.QueryRow(ctx, `SELECT payload, computed_at FROM relevance_reports WHERE id = 1`).Scan(&payload, &computedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, time.Time{}, false, nil
	}
	if err != nil {
		return nil, time.Time{}, false, err
	}
	return payload, computedAt, true, nil
}
