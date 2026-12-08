package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/onnasoft/atlas/internal/crawler"
)

// CrawlState implementa crawler.CrawlState sobre PostgreSQL.
type CrawlState struct {
	pool *pgxpool.Pool
}

// NewCrawlState crea el almacén de estado del rastreo sobre un pool ya migrado con Open.
func NewCrawlState(pool *pgxpool.Pool) *CrawlState {
	return &CrawlState{pool: pool}
}

var _ crawler.CrawlState = (*CrawlState)(nil)

func (s *CrawlState) Discover(ctx context.Context, url, host string, depth int, source string, now time.Time) error {
	// Una semilla que vuelve tras haber sido descartada reactiva la URL; el resto se deja como está.
	_, err := s.pool.Exec(ctx, `
		INSERT INTO crawl_urls (url, host, depth, source, state, next_run_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, 'pending', $5, $5, $5)
		ON CONFLICT (url) DO UPDATE
		   SET state = 'pending', next_run_at = EXCLUDED.next_run_at, updated_at = EXCLUDED.updated_at
		 WHERE crawl_urls.state = 'skipped' AND EXCLUDED.source = 'seed'`,
		url, host, depth, source, now)
	return err
}

func (s *CrawlState) ClaimDue(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]crawler.Record, error) {
	rows, err := s.pool.Query(ctx, `
		WITH due AS (
		    SELECT url FROM crawl_urls
		     WHERE state IN ('pending', 'failed', 'done') AND next_run_at <= $1
		     ORDER BY next_run_at
		     LIMIT $2
		     FOR UPDATE SKIP LOCKED
		)
		UPDATE crawl_urls c
		   SET state = 'in_flight',
		       attempts = c.attempts + 1,
		       lease_until = $3,
		       dispatch_id = gen_random_uuid()::text,
		       updated_at = $1
		  FROM due
		 WHERE c.url = due.url
		RETURNING c.url, c.host, c.depth, c.source, c.state, c.dispatch_id, c.attempts, c.next_run_at,
		          c.last_status, c.last_error, c.etag, c.last_modified, c.last_fetched_at`,
		now, limit, now.Add(lease))
	if err != nil {
		return nil, err
	}
	return collect(rows)
}

func (s *CrawlState) Get(ctx context.Context, url string) (crawler.Record, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT url, host, depth, source, state, dispatch_id, attempts, next_run_at,
		       last_status, last_error, etag, last_modified, last_fetched_at
		  FROM crawl_urls WHERE url = $1`, url)
	if err != nil {
		return crawler.Record{}, err
	}
	recs, err := collect(rows)
	if err != nil {
		return crawler.Record{}, err
	}
	if len(recs) == 0 {
		return crawler.Record{}, crawler.ErrNotFound
	}
	return recs[0], nil
}

func (s *CrawlState) Complete(ctx context.Context, url, dispatchID string, out crawler.Outcome) error {
	var fetched *time.Time
	if !out.FetchedAt.IsZero() {
		t := out.FetchedAt
		fetched = &t
	}
	var next *time.Time
	if !out.NextRunAt.IsZero() {
		t := out.NextRunAt
		next = &t
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE crawl_urls
		   SET state = $3,
		       next_run_at = COALESCE($4, next_run_at),
		       lease_until = NULL,
		       attempts = CASE WHEN $3 = 'done' THEN 0 ELSE attempts END,
		       last_status = $5,
		       last_error = $6,
		       etag = $7,
		       last_modified = $8,
		       last_fetched_at = COALESCE($9, last_fetched_at),
		       updated_at = now()
		 WHERE url = $1 AND state = 'in_flight' AND dispatch_id = $2`,
		url, dispatchID, string(out.State), next, out.HTTPStatus, out.Reason, out.ETag, out.LastModified, fetched)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return crawler.ErrStaleAttempt
	}
	return nil
}

func (s *CrawlState) RecoverExpired(ctx context.Context, now time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE crawl_urls
		   SET state = 'pending', lease_until = NULL, next_run_at = $1, updated_at = $1
		 WHERE state = 'in_flight' AND lease_until < $1`, now)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (s *CrawlState) SkipHost(ctx context.Context, host string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE crawl_urls SET state = 'skipped', updated_at = now()
		 WHERE host = $1 AND state IN ('pending', 'failed', 'done')`, host)
	return err
}

// collect lee las filas de una consulta sobre crawl_urls. Las columnas van en el orden de las consultas.
func collect(rows pgx.Rows) ([]crawler.Record, error) {
	defer rows.Close()
	var out []crawler.Record
	for rows.Next() {
		var r crawler.Record
		var state string
		var lastFetched *time.Time
		if err := rows.Scan(&r.URL, &r.Host, &r.Depth, &r.Source, &state, &r.DispatchID, &r.Attempts, &r.NextRunAt,
			&r.LastStatus, &r.LastError, &r.ETag, &r.LastModified, &lastFetched); err != nil {
			return nil, err
		}
		r.State = crawler.State(state)
		if lastFetched != nil {
			r.LastFetchedAt = *lastFetched
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// Summary cuenta las URLs por host y estado, y los documentos guardados por host.
func (s *CrawlState) Summary(ctx context.Context) ([]crawler.HostSummary, error) {
	byHost := map[string]*crawler.HostSummary{}
	summaryOf := func(host string) *crawler.HostSummary {
		if h, ok := byHost[host]; ok {
			return h
		}
		h := &crawler.HostSummary{Host: host, States: map[string]int{}}
		byHost[host] = h
		return h
	}

	rows, err := s.pool.Query(ctx, `SELECT host, state, COUNT(*), MAX(updated_at) FROM crawl_urls GROUP BY host, state`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var host, state string
		var n int
		var last time.Time
		if err := rows.Scan(&host, &state, &n, &last); err != nil {
			rows.Close()
			return nil, err
		}
		h := summaryOf(host)
		h.States[state] = n
		if last.After(h.LastActivity) {
			h.LastActivity = last
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	docs, err := s.pool.Query(ctx, `
		SELECT substring(url from '^https?://([^/?#]+)') AS host, COUNT(*)
		  FROM documents GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer docs.Close()
	for docs.Next() {
		var host *string
		var n int
		if err := docs.Scan(&host, &n); err != nil {
			return nil, err
		}
		if host != nil {
			summaryOf(*host).Documents = n
		}
	}
	if err := docs.Err(); err != nil {
		return nil, err
	}

	out := make([]crawler.HostSummary, 0, len(byHost))
	for _, h := range byHost {
		out = append(out, *h)
	}
	return out, nil
}

// ForceRevisit programa para ya todas las URLs terminadas y borra su ETag y Last-Modified, para que la
// próxima visita descargue la página completa en lugar de recibir un 304. Devuelve cuántas URLs afectó.
func (s *CrawlState) ForceRevisit(ctx context.Context, now time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE crawl_urls SET next_run_at = $1, etag = '', last_modified = '', updated_at = now()
		WHERE state = 'done'`, now)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
