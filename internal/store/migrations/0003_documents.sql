-- Índice de documentos procesados: versión, hash del contenido y duplicados.
-- El contenido en sí vive en el almacenamiento (atlas-storage); aquí solo está lo necesario para
-- decidir si un documento es nuevo, cambió o es copia de otro.
CREATE TABLE documents (
    id           TEXT PRIMARY KEY,                 -- SHA-256 de la URL canónica
    url          TEXT        NOT NULL,
    content_hash TEXT        NOT NULL,
    version      INTEGER     NOT NULL,
    duplicate_of TEXT        NOT NULL DEFAULT '',  -- id del documento original con el mismo contenido
    chunk_count  INTEGER     NOT NULL DEFAULT 0,
    title        TEXT        NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX documents_content_hash ON documents (content_hash);
