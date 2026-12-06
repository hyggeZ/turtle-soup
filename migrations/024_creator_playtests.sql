CREATE TABLE creator_playtests (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner_id bigint NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    request_key uuid NOT NULL,
    fingerprint text NOT NULL,
    title text NOT NULL,
    draft jsonb NOT NULL,
    checkpoint jsonb NOT NULL DEFAULT '{}'::jsonb,
    status text NOT NULL CHECK (status IN ('queued','running','failed','review','completed','canceled')),
    lease_until timestamptz,
    fence bigint NOT NULL DEFAULT 0,
    attempts int NOT NULL DEFAULT 0,
    resumes int NOT NULL DEFAULT 0,
    error_code text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(owner_id, request_key)
);
CREATE INDEX creator_playtests_work ON creator_playtests (updated_at,id) WHERE status IN ('queued','running');
CREATE INDEX creator_playtests_owner ON creator_playtests (owner_id,id DESC);
