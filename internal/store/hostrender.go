package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/onnasoft/atlas/internal/crawler"
)

// HostRenders guarda por host la decisión de renderizado con JavaScript.
type HostRenders struct {
	pool *pgxpool.Pool
}

// NewHostRenders crea el almacén sobre la base de datos del rastreo.
func NewHostRenders(pool *pgxpool.Pool) *HostRenders {
	return &HostRenders{pool: pool}
}

// Get devuelve la decisión de host. Un host desconocido devuelve el valor cero, sin error.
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

// Save guarda la decisión de host, creándola si no existe.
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
