-- A citation receipt is scoped to the author's run. The raw query is opt-in.
CREATE TABLE creator_reference_feedback (
    run_id bigint NOT NULL REFERENCES creator_runs(id) ON DELETE CASCADE,
    soup_id bigint NOT NULL REFERENCES soups(id) ON DELETE CASCADE,
    version bigint NOT NULL,
    query_hash bytea NOT NULL,
    query_text text,
    label text CHECK (label IN ('helpful','irrelevant')),
    revision bigint NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    PRIMARY KEY (run_id, soup_id),
    CHECK ((query_text IS NULL) = (label IS NULL)),
    CHECK (length(query_text) BETWEEN 1 AND 160)
);
CREATE INDEX creator_reference_votes ON creator_reference_feedback (updated_at DESC) WHERE label IS NOT NULL;
