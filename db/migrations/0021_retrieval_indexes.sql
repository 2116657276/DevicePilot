-- +goose Up
-- Retrieval acceleration indexes for active embedding lookups and JSONB applicability filters.
CREATE INDEX IF NOT EXISTS document_embeddings_active_chunk_model_idx
    ON document_embeddings (chunk_id, model, model_version, created_at DESC, id DESC)
    WHERE is_active;

CREATE INDEX IF NOT EXISTS knowledge_sources_applicable_brands_idx
    ON knowledge_sources USING gin (applicable_brands);

CREATE INDEX IF NOT EXISTS knowledge_sources_applicable_models_idx
    ON knowledge_sources USING gin (applicable_models);

CREATE INDEX IF NOT EXISTS document_revisions_applicable_models_idx
    ON document_revisions USING gin (applicable_models);

-- +goose Down
DROP INDEX IF EXISTS document_revisions_applicable_models_idx;
DROP INDEX IF EXISTS knowledge_sources_applicable_models_idx;
DROP INDEX IF EXISTS knowledge_sources_applicable_brands_idx;
DROP INDEX IF EXISTS document_embeddings_active_chunk_model_idx;
