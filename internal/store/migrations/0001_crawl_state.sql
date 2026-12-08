-- Persistent crawl state. Each row is a URL known to Atlas.
--
-- Estados:
--   pending    ready to be dispatched when next_run_at arrives
--   in_flight  dispatched to NATS; lease_until is the expiry of the current attempt
--   done       processed; it will be visited again at next_run_at (incremental revisit)
--   failed     failed transiently; it will be retried at next_run_at (backoff)
--   dead       ran out of attempts; it is not retried
--   skipped    discarded by policy (robots.txt, scope, limit, 404...)
CREATE TABLE crawl_urls (
    url            TEXT PRIMARY KEY,
    host           TEXT        NOT NULL,
    depth          INTEGER     NOT NULL DEFAULT 0,
    source         TEXT        NOT NULL,
    state          TEXT        NOT NULL CHECK (state IN ('pending', 'in_flight', 'done', 'failed', 'dead', 'skipped')),
    attempts       INTEGER     NOT NULL DEFAULT 0,
    next_run_at    TIMESTAMPTZ NOT NULL,
    lease_until    TIMESTAMPTZ,
    last_status    INTEGER     NOT NULL DEFAULT 0,
    last_error     TEXT        NOT NULL DEFAULT '',
    etag           TEXT        NOT NULL DEFAULT '',
    last_modified  TEXT        NOT NULL DEFAULT '',
    last_fetched_at TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Lookup of URLs ready to dispatch.
CREATE INDEX crawl_urls_due ON crawl_urls (next_run_at) WHERE state IN ('pending', 'failed', 'done');
-- Lookup of abandoned attempts.
CREATE INDEX crawl_urls_lease ON crawl_urls (lease_until) WHERE state = 'in_flight';
-- Discarding a whole host.
CREATE INDEX crawl_urls_host ON crawl_urls (host);
