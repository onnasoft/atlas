package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Claves de crawl_settings: el intervalo global usa keyRevisitGlobal y cada dominio usa su propia clave.
const (
	keyRevisitGlobal = "revisit_interval"
	keyRevisitHost   = "revisit_interval:"
)

// CrawlSettings guarda los ajustes del rastreador que se cambian desde el panel.
type CrawlSettings struct {
	pool *pgxpool.Pool
}

// NewCrawlSettings crea el almacén de ajustes sobre la base del rastreo.
func NewCrawlSettings(pool *pgxpool.Pool) *CrawlSettings {
	return &CrawlSettings{pool: pool}
}

func claveRevisita(host string) string {
	if host == "" {
		return keyRevisitGlobal
	}
	return keyRevisitHost + host
}

// RevisitInterval devuelve el intervalo guardado para host ("" es el global). Cero si no hay valor.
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

// SetRevisitInterval guarda el intervalo de host. Con d = 0 borra el valor: el dominio vuelve al global.
// Las revisitas ya programadas conservan su fecha; las siguientes usan el nuevo valor.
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

// ListHostRevisits devuelve los intervalos propios de cada dominio, por host.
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
