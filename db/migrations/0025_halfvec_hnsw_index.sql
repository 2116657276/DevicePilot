-- +goose Up
DROP INDEX IF EXISTS document_embeddings_active_vector_idx;
CREATE INDEX document_embeddings_active_vector_idx
    ON document_embeddings USING hnsw ((embedding::halfvec(1024)) halfvec_cosine_ops)
    WHERE is_active;

-- +goose Down
DROP INDEX IF EXISTS document_embeddings_active_vector_idx;
CREATE INDEX document_embeddings_active_vector_idx
    ON document_embeddings USING hnsw (embedding vector_cosine_ops)
    WHERE is_active;
