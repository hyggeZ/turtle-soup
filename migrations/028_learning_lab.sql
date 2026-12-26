ALTER TABLE creator_reference_feedback ADD COLUMN consent boolean NOT NULL DEFAULT false;

CREATE TABLE learning_reviews (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    run_id bigint NOT NULL,
    soup_id bigint NOT NULL,
    revision bigint NOT NULL,
    reviewer_id bigint REFERENCES users(id) ON DELETE SET NULL,
    approved boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    FOREIGN KEY(run_id,soup_id) REFERENCES creator_reference_feedback(run_id,soup_id) ON DELETE CASCADE,
    UNIQUE(run_id,soup_id,revision)
);

CREATE VIEW learning_queue AS
SELECT f.run_id, f.soup_id, f.revision, r.owner_id, f.query_text, f.label='helpful' AS helpful,
       s.title,left(s.surface,600) AS surface, v.id AS review_id,v.approved
FROM creator_reference_feedback f
JOIN creator_runs r ON r.id=f.run_id
JOIN soups s ON s.id=f.soup_id AND s.version=f.version
LEFT JOIN learning_reviews v USING(run_id,soup_id,revision)
WHERE f.label IS NOT NULL AND f.consent AND r.status='completed'
AND r.created_at >= statement_timestamp()-interval '30 days'
AND s.hidden_at IS NULL AND s.deleted_at IS NULL;

-- The same bounded window and immutable review IDs drive both training and
-- serving. A changed vote or withdrawn permission removes its review at once.
CREATE VIEW learning_samples AS
SELECT * FROM learning_queue WHERE approved ORDER BY review_id DESC LIMIT 500;

CREATE VIEW learning_snapshot AS
SELECT encode(sha256(convert_to(coalesce(string_agg(review_id::text,',' ORDER BY review_id),''),'UTF8')),'hex') AS fingerprint
FROM learning_samples;

CREATE TABLE learning_candidates (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    algorithm text NOT NULL,
    fingerprint text NOT NULL,
    report jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    UNIQUE(algorithm,fingerprint)
);
CREATE TABLE learning_control (
    singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
    epoch bigint NOT NULL DEFAULT 0,
    published bigint REFERENCES learning_candidates(id)
);
INSERT INTO learning_control DEFAULT VALUES;
CREATE TABLE learning_log (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor_id bigint REFERENCES users(id) ON DELETE SET NULL,
    action text NOT NULL CHECK(action IN ('approve','exclude','publish','rollback','rebuild')),
    candidate bigint REFERENCES learning_candidates(id),
    created_at timestamptz NOT NULL DEFAULT statement_timestamp()
);
