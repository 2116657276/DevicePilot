package postgres

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/pgvector/pgvector-go"

	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

// insertRevisionIndex runs inside the revision transaction. Avoid temporary
// table setup for small revisions and keyword-only documents.
func insertRevisionIndex(ctx context.Context, tx pgx.Tx, parsed knowledge.ParsedDocument) error {
	if len(parsed.Embeddings) >= 64 {
		return copyRevisionIndex(ctx, tx, parsed)
	}
	for _, chunk := range parsed.Chunks {
		models, marshalErr := json.Marshal(chunk.ApplicableModels)
		if marshalErr != nil {
			return marshalErr
		}
		if _, err := tx.Exec(ctx, `INSERT INTO document_chunks (id, revision_id, chunk_index, title, section, page, content, content_hash, language, parser_version, applicable_models) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`, chunk.ID, chunk.RevisionID, chunk.ChunkIndex, chunk.Title, chunk.Section, chunk.Page, chunk.Content, chunk.ContentHash, chunk.Language, chunk.ParserVersion, models); err != nil {
			return err
		}
	}
	for _, embedding := range parsed.Embeddings {
		if _, err := tx.Exec(ctx, `INSERT INTO document_embeddings (id, chunk_id, model, model_version, dimensions, embedding, batch_id, normalized, is_active, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, true, $9)`, uuid.New(), embedding.ChunkID, embedding.Model, embedding.ModelVersion, embedding.Dimensions, pgvector.NewVector(embedding.Vector), embedding.BatchID, embedding.Normalized, embedding.CreatedAt); err != nil {
			return err
		}
	}

	return nil
}

func copyRevisionIndex(ctx context.Context, tx pgx.Tx, parsed knowledge.ParsedDocument) error {
	_, err := tx.CopyFrom(ctx, pgx.Identifier{"document_chunks"}, []string{"id", "revision_id", "chunk_index", "title", "section", "page", "content", "content_hash", "language", "parser_version", "applicable_models"}, pgx.CopyFromSlice(len(parsed.Chunks), func(i int) ([]any, error) {
		c := parsed.Chunks[i]
		models, err := json.Marshal(c.ApplicableModels)
		if err != nil {
			return nil, err
		}
		return []any{c.ID, c.RevisionID, c.ChunkIndex, c.Title, c.Section, c.Page, c.Content, c.ContentHash, c.Language, c.ParserVersion, models}, nil
	}))
	if err != nil {
		return err
	}
	// Use pgx's built-in binary real[] codec. Cast to vector only on the server,
	// keeping the final constraints and HNSW maintenance in the same transaction.
	if _, err = tx.Exec(ctx, `CREATE TEMP TABLE revision_embedding_stage ON COMMIT DROP AS
        SELECT id, chunk_id, model, model_version, dimensions, embedding::real[] AS embedding, batch_id, normalized, created_at
        FROM document_embeddings WITH NO DATA`); err != nil {
		return err
	}
	_, err = tx.CopyFrom(ctx, pgx.Identifier{"pg_temp", "revision_embedding_stage"}, []string{"id", "chunk_id", "model", "model_version", "dimensions", "embedding", "batch_id", "normalized", "created_at"}, pgx.CopyFromSlice(len(parsed.Embeddings), func(i int) ([]any, error) {
		e := parsed.Embeddings[i]
		return []any{uuid.New(), e.ChunkID, e.Model, e.ModelVersion, e.Dimensions, e.Vector, e.BatchID, e.Normalized, e.CreatedAt}, nil
	}))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO document_embeddings (id, chunk_id, model, model_version, dimensions, embedding, batch_id, normalized, is_active, created_at)
        SELECT id, chunk_id, model, model_version, dimensions, embedding::vector, batch_id, normalized, true, created_at
        FROM pg_temp.revision_embedding_stage`)
	return err
}
