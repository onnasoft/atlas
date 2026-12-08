package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// crawl_settings keys: the global interval uses keyRevisitGlobal and each domain uses its own key.
const (
	keyRevisitGlobal = "revisit_interval"
	keyRevisitHost   = "revisit_interval:"
)

// CrawlSettings stores the crawler settings that are changed from the admin panel.
type CrawlSettings struct {
	pool *pgxpool.Pool
}

// NewCrawlSettings creates the settings store on the crawl database.
func NewCrawlSettings(pool *pgxpool.Pool) *CrawlSettings {
	return &CrawlSettings{pool: pool}
}

func claveRevisita(host string) string {
	if host == "" {
		return keyRevisitGlobal
	}
	return keyRevisitHost + host
}

// RevisitInterval returns the interval stored for host ("" is the global one). Zero if there is no value.
func (s *CrawlSettings) RevisitInterval(ctx context.Context, host string) (time.Duration, error) {
	var raw string
	err := s.pool.QueryRow(ctx, `SELECT value FROM crawl_settings WHERE key = $1`, claveRevisita(host)).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return time.ParseDuration(raw)
}

// SetRevisitInterval stores the interval for host. With d = 0 it deletes the value: the domain goes back to the global one.
// Revisits already scheduled keep their date; the next ones use the new value.
func (s *CrawlSettings) SetRevisitInterval(ctx context.Context, host string, d time.Duration) error {
	if d == 0 {
		_, err := s.pool.Exec(ctx, `DELETE FROM crawl_settings WHERE key = $1`, claveRevisita(host))
		return err
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO crawl_settings (key, value, updated_at) VALUES ($1, $2, now())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`,
		claveRevisita(host), d.String())
	return err
}

// ListHostRevisits returns the specific interval of each domain, by host.
func (s *CrawlSettings) ListHostRevisits(ctx context.Context) (map[string]time.Duration, error) {
	rows, err := s.pool.Query(ctx, `SELECT key, value FROM crawl_settings WHERE starts_with(key, $1)`, keyRevisitHost)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Duration{}
	for rows.Next() {
		var key, raw string
		if err := rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		d, err := time.ParseDuration(raw)
		if err != nil {
			return nil, err
		}
		out[strings.TrimPrefix(key, keyRevisitHost)] = d
	}
	return out, rows.Err()
}
