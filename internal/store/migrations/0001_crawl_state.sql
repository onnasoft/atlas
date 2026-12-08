-- Estado persistente del rastreo. Cada fila es una URL conocida por Atlas.
--
-- Estados:
--   pending    lista para despacharse cuando next_run_at llegue
--   in_flight  despachada a NATS; lease_until es el vencimiento del intento actual
--   done       procesada; se volverá a visitar en next_run_at (revisita incremental)
--   failed     falló de forma transitoria; se reintentará en next_run_at (backoff)
--   dead       agotó los intentos; no se vuelve a intentar
--   skipped    descartada por política (robots.txt, alcance, límite, 404...)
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

-- Búsqueda de URLs listas para despachar.
CREATE INDEX crawl_urls_due ON crawl_urls (next_run_at) WHERE state IN ('pending', 'failed', 'done');
-- Búsqueda de intentos abandonados.
CREATE INDEX crawl_urls_lease ON crawl_urls (lease_until) WHERE state = 'in_flight';
-- Descarte de un host completo.
CREATE INDEX crawl_urls_host ON crawl_urls (host);
