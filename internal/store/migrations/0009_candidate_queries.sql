-- Candidate evaluation queries proposed by the assistant. They become judgments only after a person
-- approves them; until then they are just suggestions. The query text is unique, so generating again
-- adds only the queries that are new.
CREATE TABLE candidate_queries (
    id           BIGSERIAL   PRIMARY KEY,
    query        TEXT        NOT NULL UNIQUE,
    language     TEXT        NOT NULL DEFAULT '',
    rationale    TEXT        NOT NULL DEFAULT '',
    document_ids TEXT[]      NOT NULL DEFAULT '{}',
    status       TEXT        NOT NULL DEFAULT 'candidate' CHECK (status IN ('candidate', 'approved', 'rejected')),
    model        TEXT        NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
