-- +goose Up
-- A source can publish multiple immutable revisions. The revision-level
-- uniqueness keeps a changed hash from silently replacing an old version.
ALTER TABLE knowledge_sources
    DROP CONSTRAINT IF EXISTS knowledge_sources_source_id_key;

ALTER TABLE knowledge_sources
    DROP CONSTRAINT IF EXISTS knowledge_sources_source_revision_key;

ALTER TABLE knowledge_sources
    ADD CONSTRAINT knowledge_sources_source_revision_key UNIQUE (source_id, revision);

-- +goose Down
ALTER TABLE knowledge_sources
    DROP CONSTRAINT IF EXISTS knowledge_sources_source_revision_key;

ALTER TABLE knowledge_sources
    ADD CONSTRAINT knowledge_sources_source_id_key UNIQUE (source_id);
