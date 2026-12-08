-- Crawler settings the administrator changes at runtime (e.g. the revisit interval).
CREATE TABLE crawl_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
