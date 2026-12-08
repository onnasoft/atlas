-- Ajustes del rastreador que el administrador cambia en caliente (p. ej. el intervalo de revisita).
CREATE TABLE crawl_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
