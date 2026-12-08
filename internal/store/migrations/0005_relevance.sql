-- Relevance judgments: for each query, which grade (0, 1 or 2) each chunk deserves.
-- A chunk with grade 0 is judged not relevant; one without a row is not judged.
CREATE TABLE relevance_judgments (
    query       TEXT        NOT NULL,
    chunk_id    TEXT        NOT NULL,
    document_id TEXT        NOT NULL DEFAULT '',
    url         TEXT        NOT NULL DEFAULT '',
    grade       SMALLINT    NOT NULL CHECK (grade BETWEEN 0 AND 2),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (query, chunk_id)
);
