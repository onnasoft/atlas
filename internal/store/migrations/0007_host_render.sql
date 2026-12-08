-- Per-host decision on whether its content depends on JavaScript. Empty mode: still under observation.
CREATE TABLE host_render (
    host        TEXT PRIMARY KEY,
    mode        TEXT NOT NULL DEFAULT '' CHECK (mode IN ('', 'static', 'js')),
    samples     INTEGER NOT NULL DEFAULT 0,
    js_votes    INTEGER NOT NULL DEFAULT 0,
    decided_at  TIMESTAMPTZ,
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
