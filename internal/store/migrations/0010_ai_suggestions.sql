-- Grades suggested by the assistant for each query and result. A suggestion is not a judgment: the report
-- only counts relevance_judgments, which are written by people. A person accepts a suggestion by grading
-- the result themselves.
CREATE TABLE ai_suggestions (
    query      TEXT        NOT NULL,
    chunk_id   TEXT        NOT NULL,
    grade      SMALLINT    NOT NULL CHECK (grade BETWEEN 0 AND 2),
    reason     TEXT        NOT NULL DEFAULT '',
    model      TEXT        NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (query, chunk_id)
);
