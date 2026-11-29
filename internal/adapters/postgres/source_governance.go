package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
)

func (s *Store) UpdateKnowledgeSourceGovernance(ctx context.Context, update application.SourceGovernanceUpdate) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	if response, replayed, err := checkIdempotencyJSON(ctx, tx, update.Actor.ID, "knowledge_source_governance", update.IdempotencyKey, update.RequestHash); err != nil {
		return err
	} else if replayed {
		_ = response
		return tx.Commit(ctx)
	}
	var sourceUUID uuid.UUID
	var contentHash string
	if err := tx.QueryRow(ctx, `SELECT id, content_sha256 FROM knowledge_sources WHERE source_id = $1 AND revision = $2 FOR UPDATE`, update.SourceID, update.Revision).Scan(&sourceUUID, &contentHash); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNotFound
		}
		return err
	}
	if !strings.EqualFold(strings.TrimSpace(contentHash), strings.TrimSpace(update.ContentSHA256)) {
		return domain.ErrConflict
	}
	if _, err := tx.Exec(ctx, `UPDATE knowledge_sources SET allowed_use = $1, allow_external_processing = $2, review_status = $3, reviewer_id = $4, reviewed_at = $5, notes = $6 WHERE source_id = $7 AND revision = $8`, update.AllowedUse, update.AllowExternalProcessing, string(update.ReviewStatus), nullableUUID(update.ReviewerID), nullableTime(update.ReviewedAt), update.Notes, update.SourceID, update.Revision); err != nil {
		return translateDBError(err)
	}
	entry := update.Audit
	entry.ObjectID = sourceUUID
	entry.ParameterHash = update.RequestHash
	if err := insertAudit(ctx, tx, entry); err != nil {
		return err
	}
	response, err := json.Marshal(struct {
		SourceID      string `json:"source_id"`
		Revision      string `json:"revision"`
		ContentSHA256 string `json:"content_sha256"`
	}{update.SourceID, update.Revision, strings.ToLower(update.ContentSHA256)})
	if err != nil {
		return err
	}
	if err := insertIdempotency(ctx, tx, update.Actor.ID, "knowledge_source_governance", entry.ObjectID, update.IdempotencyKey, update.RequestHash, response, update.Now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
