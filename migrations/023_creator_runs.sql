CREATE TABLE creator_runs (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    skill text NOT NULL,
    status text NOT NULL CHECK (status IN ('running','completed','failed','canceled')),
    trace_id text NOT NULL DEFAULT '',
    events jsonb NOT NULL DEFAULT '[]'::jsonb,
    error_code text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz
);
CREATE INDEX creator_runs_recent_idx ON creator_runs (created_at DESC, id DESC);
