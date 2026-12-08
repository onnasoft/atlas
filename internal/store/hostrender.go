package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/onnasoft/atlas/internal/crawler"
)

// HostRenders stores per host the decision to render with JavaScript.
type HostRenders struct {
	pool *pgxpool.Pool
}

// NewHostRenders creates the store on the crawl database.
func NewHostRenders(pool *pgxpool.Pool) *HostRenders {
	return &HostRenders{pool: pool}
}

// Get returns the decision for the host. An unknown host returns the zero value, without an error.
func (h *HostRenders) Get(ctx context.Context, host string) (crawler.HostRender, error) {
	var hr crawler.HostRender
	var decided *time.Time
	err := h.pool.QueryRow(ctx,
		`SELECT mode, samples, js_votes, decided_at FROM host_render WHERE host = $1`, host,
	).Scan(&hr.Mode, &hr.Samples, &hr.JSVotes, &decided)
	if errors.Is(err, pgx.ErrNoRows) {
		return crawler.HostRender{}, nil
	}
	if err != nil {
		return crawler.HostRender{}, err
	}
	if decided != nil {
		hr.DecidedAt = *decided
	}
	return hr, nil
}

// Save stores the decision for the host, creating it if it does not exist.
func (h *HostRenders) Save(ctx context.Context, host string, hr crawler.HostRender) error {
	var decided *time.Time
	if !hr.DecidedAt.IsZero() {
		t := hr.DecidedAt
		decided = &t
	}
	_, err := h.pool.Exec(ctx, `
		INSERT INTO host_render (host, mode, samples, js_votes, decided_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, now())
		ON CONFLICT (host) DO UPDATE SET
			mode = EXCLUDED.mode, samples = EXCLUDED.samples, js_votes = EXCLUDED.js_votes,
			decided_at = EXCLUDED.decided_at, updated_at = now()`,
		host, hr.Mode, hr.Samples, hr.JSVotes, decided)
	return err
}
