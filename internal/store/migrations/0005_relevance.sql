-- Juicios de relevancia: para cada consulta, qué nota (0, 1 o 2) merece cada fragmento.
-- Un fragmento con grade 0 está juzgado como no relevante; uno sin fila no está juzgado.
CREATE TABLE relevance_judgments (
    query       TEXT        NOT NULL,
    chunk_id    TEXT        NOT NULL,
    document_id TEXT        NOT NULL DEFAULT '',
    url         TEXT        NOT NULL DEFAULT '',
    grade       SMALLINT    NOT NULL CHECK (grade BETWEEN 0 AND 2),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (query, chunk_id)
);
