-- +goose Up
-- Knowledge ingestion fields are additive so the first phase schema remains
-- usable while source registration and index rebuilding are introduced.

ALTER TABLE knowledge_sources
    ADD COLUMN IF NOT EXISTS visibility text NOT NULL DEFAULT 'private',
    ADD COLUMN IF NOT EXISTS owner_id uuid REFERENCES users(id),
    ADD COLUMN IF NOT EXISTS reviewer_id uuid REFERENCES users(id),
    ADD COLUMN IF NOT EXISTS reviewed_at timestamptz,
    ADD COLUMN IF NOT EXISTS notes text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS applicable_brands jsonb NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE knowledge_sources
    DROP CONSTRAINT IF EXISTS knowledge_sources_visibility_check;

ALTER TABLE knowledge_sources
    ADD CONSTRAINT knowledge_sources_visibility_check
    CHECK (visibility IN ('public', 'internal', 'private'));

ALTER TABLE knowledge_documents
    ADD CONSTRAINT knowledge_documents_source_type_unique UNIQUE (source_id, document_type);

ALTER TABLE document_revisions
    ADD COLUMN IF NOT EXISTS object_key text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS updated_at timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN IF NOT EXISTS index_batch_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS failure_reason text NOT NULL DEFAULT '';

ALTER TABLE document_chunks
    ADD COLUMN IF NOT EXISTS language text NOT NULL DEFAULT 'und',
    ADD COLUMN IF NOT EXISTS parser_version text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS applicable_models jsonb NOT NULL DEFAULT '[]'::jsonb;

ALTER TABLE document_embeddings
    ADD COLUMN IF NOT EXISTS id uuid DEFAULT gen_random_uuid(),
    ADD COLUMN IF NOT EXISTS model_version text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS batch_id text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS normalized boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS is_active boolean NOT NULL DEFAULT true;

ALTER TABLE document_embeddings
    ALTER COLUMN id SET NOT NULL;

ALTER TABLE document_embeddings
    DROP CONSTRAINT IF EXISTS document_embeddings_pkey;

ALTER TABLE document_embeddings
    ADD CONSTRAINT document_embeddings_pkey PRIMARY KEY (id);

ALTER TABLE document_embeddings
    DROP CONSTRAINT IF EXISTS document_embeddings_chunk_model_batch_key;

ALTER TABLE document_embeddings
    ADD CONSTRAINT document_embeddings_chunk_model_batch_key
    UNIQUE (chunk_id, model, model_version, batch_id);

CREATE INDEX IF NOT EXISTS knowledge_sources_visibility_idx ON knowledge_sources (visibility, owner_id);
CREATE INDEX IF NOT EXISTS document_revisions_status_idx ON document_revisions (status, updated_at DESC);
CREATE INDEX IF NOT EXISTS document_chunks_revision_idx ON document_chunks (revision_id, chunk_index);
CREATE INDEX IF NOT EXISTS document_embeddings_active_vector_idx
    ON document_embeddings USING hnsw (embedding vector_cosine_ops)
    WHERE is_active;

-- +goose Down
DROP INDEX IF EXISTS document_embeddings_active_vector_idx;
DROP INDEX IF EXISTS document_chunks_revision_idx;
DROP INDEX IF EXISTS document_revisions_status_idx;
DROP INDEX IF EXISTS knowledge_sources_visibility_idx;
ALTER TABLE document_embeddings DROP CONSTRAINT IF EXISTS document_embeddings_chunk_model_batch_key;
ALTER TABLE document_embeddings DROP CONSTRAINT IF EXISTS document_embeddings_pkey;
ALTER TABLE document_embeddings ADD CONSTRAINT document_embeddings_pkey PRIMARY KEY (chunk_id);
ALTER TABLE document_embeddings DROP COLUMN IF EXISTS is_active;
ALTER TABLE document_embeddings DROP COLUMN IF EXISTS normalized;
ALTER TABLE document_embeddings DROP COLUMN IF EXISTS batch_id;
ALTER TABLE document_embeddings DROP COLUMN IF EXISTS model_version;
ALTER TABLE document_embeddings DROP COLUMN IF EXISTS id;
ALTER TABLE document_chunks DROP COLUMN IF EXISTS applicable_models;
ALTER TABLE document_chunks DROP COLUMN IF EXISTS parser_version;
ALTER TABLE document_chunks DROP COLUMN IF EXISTS language;
ALTER TABLE document_revisions DROP COLUMN IF EXISTS failure_reason;
ALTER TABLE document_revisions DROP COLUMN IF EXISTS index_batch_id;
ALTER TABLE document_revisions DROP COLUMN IF EXISTS updated_at;
ALTER TABLE document_revisions DROP COLUMN IF EXISTS object_key;
ALTER TABLE knowledge_documents DROP CONSTRAINT IF EXISTS knowledge_documents_source_type_unique;
ALTER TABLE knowledge_sources DROP CONSTRAINT IF EXISTS knowledge_sources_visibility_check;
ALTER TABLE knowledge_sources DROP COLUMN IF EXISTS notes;
ALTER TABLE knowledge_sources DROP COLUMN IF EXISTS reviewed_at;
ALTER TABLE knowledge_sources DROP COLUMN IF EXISTS reviewer_id;
ALTER TABLE knowledge_sources DROP COLUMN IF EXISTS owner_id;
ALTER TABLE knowledge_sources DROP COLUMN IF EXISTS visibility;
ALTER TABLE knowledge_sources DROP COLUMN IF EXISTS applicable_brands;
