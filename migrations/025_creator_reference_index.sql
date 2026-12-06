CREATE TABLE creator_reference_embeddings (
    soup_id bigint NOT NULL REFERENCES soups(id) ON DELETE CASCADE,
    space text NOT NULL,
    version bigint NOT NULL,
    vector double precision[] NOT NULL,
    PRIMARY KEY (space,soup_id),
    CHECK (cardinality(vector) BETWEEN 1 AND 4096)
);
