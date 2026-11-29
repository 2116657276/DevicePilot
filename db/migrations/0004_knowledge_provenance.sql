-- +goose Up
-- Additive provenance fields for the source manifest and original file.
-- Existing migrations are immutable; this migration is the first place where
-- terms and media type become queryable business metadata.

ALTER TABLE knowledge_sources
    ADD COLUMN IF NOT EXISTS terms_url text NOT NULL DEFAULT '';

ALTER TABLE knowledge_documents
    ADD COLUMN IF NOT EXISTS file_media_type text NOT NULL DEFAULT 'application/octet-stream';

CREATE INDEX IF NOT EXISTS knowledge_sources_revision_idx
    ON knowledge_sources (source_id, revision);

-- +goose Down
DROP INDEX IF EXISTS knowledge_sources_revision_idx;
ALTER TABLE knowledge_documents DROP COLUMN IF EXISTS file_media_type;
ALTER TABLE knowledge_sources DROP COLUMN IF EXISTS terms_url;
