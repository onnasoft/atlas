-- The last relevance report, saved so the page can show it without recalculating.
CREATE TABLE IF NOT EXISTS relevance_reports (
    id          SMALLINT PRIMARY KEY CHECK (id = 1),
    payload     JSONB NOT NULL,
    computed_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
