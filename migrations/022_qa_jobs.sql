CREATE TABLE qa_jobs (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    operation_id TEXT NOT NULL,
    draft_hash BYTEA NOT NULL CHECK (length(draft_hash) = 32),
    draft JSONB,
    report JSONB,
    status TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','succeeded','failed')),
    error_code TEXT NOT NULL DEFAULT '' CHECK (error_code IN ('','quota','expired','invalid','unavailable')),
    attempt INTEGER NOT NULL DEFAULT 0 CHECK (attempt BETWEEN 0 AND 3),
    run_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    publish_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    lease_until TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    run_before TIMESTAMPTZ NOT NULL DEFAULT NOW() + INTERVAL '3 minutes',
    expires_at TIMESTAMPTZ NOT NULL DEFAULT NOW() + INTERVAL '30 minutes',
    UNIQUE (owner_id, operation_id),
    CHECK ((status IN ('queued','running')) = (draft IS NOT NULL)),
    CHECK ((status = 'running') = (lease_until IS NOT NULL)),
    CHECK ((status = 'succeeded') = (report IS NOT NULL)),
    CHECK ((status = 'failed') = (error_code <> ''))
);

CREATE INDEX qa_jobs_relay_idx ON qa_jobs (publish_at, id) WHERE status IN ('queued', 'running');
CREATE INDEX qa_jobs_expiry_idx ON qa_jobs (expires_at);
