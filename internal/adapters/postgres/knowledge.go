package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/pgvector/pgvector-go"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

func (s *Store) RegisterKnowledgeAndEnqueue(ctx context.Context, source knowledge.SourceRegistration, document knowledge.Document, revision knowledge.DocumentRevision, entry audit.Entry, args application.ParseRevisionArgs) (application.KnowledgeRegistrationOutcome, error) {
	return s.registerKnowledgeAndEnqueue(ctx, source, document, revision, entry, args, "", "")
}

func knowledgeLayer(value knowledge.KnowledgeLayer) string {
	if value == "" {
		return string(knowledge.LayerExactModel)
	}
	return string(value)
}

func marshalJSONArray(values []string) ([]byte, error) {
	if values == nil {
		values = []string{}
	}
	return json.Marshal(values)
}

func (s *Store) RegisterKnowledgeAndEnqueueIdempotent(ctx context.Context, source knowledge.SourceRegistration, document knowledge.Document, revision knowledge.DocumentRevision, entry audit.Entry, args application.ParseRevisionArgs, idempotencyKey, requestHash string) (application.KnowledgeRegistrationOutcome, error) {
	return s.registerKnowledgeAndEnqueue(ctx, source, document, revision, entry, args, idempotencyKey, requestHash)
}

func (s *Store) registerKnowledgeAndEnqueue(ctx context.Context, source knowledge.SourceRegistration, document knowledge.Document, revision knowledge.DocumentRevision, entry audit.Entry, args application.ParseRevisionArgs, idempotencyKey, requestHash string) (application.KnowledgeRegistrationOutcome, error) {
	if err := source.Validate(); err != nil {
		return application.KnowledgeRegistrationOutcome{}, err
	}
	if err := document.Validate(); err != nil || document.SourceID != source.ID {
		return application.KnowledgeRegistrationOutcome{}, domain.ErrValidation
	}
	if err := revision.Validate(); err != nil || revision.DocumentID != document.ID {
		return application.KnowledgeRegistrationOutcome{}, domain.ErrValidation
	}
	if err := args.Validate(); err != nil {
		return application.KnowledgeRegistrationOutcome{}, err
	}
	if s == nil || s.Pool == nil || (s.snapshotPayload == "" && s.knowledgeTaskInserter == nil) {
		return application.KnowledgeRegistrationOutcome{}, fmt.Errorf("%w: knowledge task inserter is not configured", domain.ErrDependency)
	}
	sourceModels, err := marshalJSONArray(source.ApplicableModels)
	if err != nil {
		return application.KnowledgeRegistrationOutcome{}, err
	}
	sourceBrands, err := marshalJSONArray(source.ApplicableBrands)
	if err != nil {
		return application.KnowledgeRegistrationOutcome{}, err
	}
	revisionModels, err := marshalJSONArray(revision.ApplicableModels)
	if err != nil {
		return application.KnowledgeRegistrationOutcome{}, err
	}
	sourceFirmwareFamilies, err := marshalJSONArray(source.ApplicableFirmwareFamilies)
	if err != nil {
		return application.KnowledgeRegistrationOutcome{}, err
	}
	sourceFirmwareVersions, err := marshalJSONArray(source.ApplicableFirmwareVersions)
	if err != nil {
		return application.KnowledgeRegistrationOutcome{}, err
	}
	revisionFirmwareFamilies, err := marshalJSONArray(revision.ApplicableFirmwareFamilies)
	if err != nil {
		return application.KnowledgeRegistrationOutcome{}, err
	}
	revisionFirmwareVersions, err := marshalJSONArray(revision.ApplicableFirmwareVersions)
	if err != nil {
		return application.KnowledgeRegistrationOutcome{}, err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return application.KnowledgeRegistrationOutcome{}, err
	}
	defer rollback(ctx, tx)
	if strings.TrimSpace(idempotencyKey) != "" {
		if err := acquireIdempotencyLock(ctx, tx, entry.ActorID, "knowledge_source_register", idempotencyKey); err != nil {
			return application.KnowledgeRegistrationOutcome{}, err
		}
		var existingHash string
		err = tx.QueryRow(ctx, `SELECT request_hash FROM idempotency_records WHERE actor_id = $1 AND action = $2 AND idempotency_key = $3 FOR UPDATE`, entry.ActorID, "knowledge_source_register", idempotencyKey).Scan(&existingHash)
		if err == nil {
			if existingHash != requestHash {
				return application.KnowledgeRegistrationOutcome{}, domain.ErrIdempotencyConflict
			}
			return application.KnowledgeRegistrationOutcome{Created: false}, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return application.KnowledgeRegistrationOutcome{}, err
		}
	}
	inserted, err := tx.Exec(ctx, `
		INSERT INTO knowledge_sources (id, source_id, title, publisher, canonical_url, terms_url, retrieved_at, revision, license, allowed_use, content_sha256, applicable_brands, applicable_models, applicable_firmware_families, applicable_firmware_versions, allow_external_processing, review_status, created_at, visibility, owner_id, reviewer_id, reviewed_at, notes, knowledge_layer)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24)
		ON CONFLICT (source_id, revision) DO NOTHING`,
		source.ID, source.SourceID, source.Title, source.Publisher, source.CanonicalURL, source.TermsURL, source.RetrievedAt, source.Revision, source.License, source.AllowedUse, source.ContentSHA256, sourceBrands, sourceModels, sourceFirmwareFamilies, sourceFirmwareVersions, source.AllowExternalProcessing, source.ReviewStatus, source.CreatedAt, source.Visibility, nullableUUID(source.OwnerID), nullableUUID(source.ReviewerID), nullableTime(source.ReviewedAt), source.Notes, knowledgeLayer(source.KnowledgeLayer))
	if err != nil {
		return application.KnowledgeRegistrationOutcome{}, translateDBError(err)
	}
	created := inserted.RowsAffected() == 1
	if !created {
		var existingID uuid.UUID
		var existingHash string
		if err := tx.QueryRow(ctx, `SELECT id, content_sha256 FROM knowledge_sources WHERE source_id = $1 AND revision = $2 FOR UPDATE`, source.SourceID, source.Revision).Scan(&existingID, &existingHash); errors.Is(err, pgx.ErrNoRows) {
			return application.KnowledgeRegistrationOutcome{}, domain.ErrConflict
		} else if err != nil {
			return application.KnowledgeRegistrationOutcome{}, err
		} else if existingID != source.ID || !strings.EqualFold(existingHash, source.ContentSHA256) {
			return application.KnowledgeRegistrationOutcome{}, domain.ErrConflict
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO knowledge_documents (id, source_id, document_type, file_media_type, language, created_at) VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (source_id, document_type) DO NOTHING`, document.ID, document.SourceID, document.DocumentType, document.FileMediaType, document.Language, document.CreatedAt); err != nil {
		return application.KnowledgeRegistrationOutcome{}, translateDBError(err)
	}
	insertedRevision, err := tx.Exec(ctx, `INSERT INTO document_revisions (id, document_id, revision, content_sha256, status, parser_version, applicable_models, applicable_firmware_families, applicable_firmware_versions, created_at, object_key, updated_at, index_batch_id, failure_reason, knowledge_layer, snapshot_payload_sha256) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, NULLIF($16, '')) ON CONFLICT DO NOTHING`, revision.ID, revision.DocumentID, revision.Revision, revision.ContentSHA256, revision.Status, revision.ParserVersion, revisionModels, revisionFirmwareFamilies, revisionFirmwareVersions, revision.CreatedAt, revision.ObjectKey, revision.UpdatedAt, revision.IndexBatchID, revision.FailureReason, knowledgeLayer(revision.KnowledgeLayer), s.snapshotPayload)
	if err != nil {
		return application.KnowledgeRegistrationOutcome{}, translateDBError(err)
	}
	if s.snapshotPayload != "" {
		var storedPayload, review, visibility string
		err := tx.QueryRow(ctx, `
			SELECT COALESCE(r.snapshot_payload_sha256, ''), src.review_status, src.visibility
			FROM document_revisions r
			JOIN knowledge_documents d ON d.id = r.document_id
			JOIN knowledge_sources src ON src.id = d.source_id
			WHERE r.id=$1 FOR UPDATE OF r
		`, revision.ID).Scan(&storedPayload, &review, &visibility)
		if err != nil {
			return application.KnowledgeRegistrationOutcome{}, err
		}
		if storedPayload != s.snapshotPayload || review != "approved" || visibility != "public" {
			return application.KnowledgeRegistrationOutcome{}, fmt.Errorf("%w: snapshot revision conflicts with stored provenance", domain.ErrConflict)
		}
		// The source may already exist when importing a new parser revision.
		created = insertedRevision.RowsAffected() == 1
	}
	if created {
		if err := insertAudit(ctx, tx, entry); err != nil {
			return application.KnowledgeRegistrationOutcome{}, err
		}
	}
	var task application.EnqueuedTask
	if s.snapshotPayload == "" {
		task, err = s.knowledgeTaskInserter.EnqueueKnowledgeRevisionParseTx(ctx, tx, args)
		if err != nil {
			return application.KnowledgeRegistrationOutcome{}, err
		}
	}
	if strings.TrimSpace(idempotencyKey) != "" {
		response, marshalErr := json.Marshal(struct {
			SourceID   uuid.UUID `json:"sourceId"`
			DocumentID uuid.UUID `json:"documentId"`
			RevisionID uuid.UUID `json:"revisionId"`
		}{source.ID, document.ID, revision.ID})
		if marshalErr != nil {
			return application.KnowledgeRegistrationOutcome{}, marshalErr
		}
		if _, err := tx.Exec(ctx, `INSERT INTO idempotency_records (id, actor_id, action, object_id, idempotency_key, request_hash, response_json, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, uuid.New(), entry.ActorID, "knowledge_source_register", source.ID, idempotencyKey, requestHash, response, source.CreatedAt); err != nil {
			return application.KnowledgeRegistrationOutcome{}, translateDBError(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return application.KnowledgeRegistrationOutcome{}, err
	}
	return application.KnowledgeRegistrationOutcome{Task: task, Created: created}, nil
}

func (s *Store) GetKnowledgeRevision(ctx context.Context, actor identity.User, revisionID uuid.UUID) (application.KnowledgeRevisionContext, error) {
	var source application.KnowledgeRevisionContext
	var sourceModels, sourceBrands, sourceFirmwareFamilies, sourceFirmwareVersions, revisionModels, revisionFirmwareFamilies, revisionFirmwareVersions []byte
	var ownerID pgtype.UUID
	var visibility, reviewStatus, revisionStatus, sourceLayer, revisionLayer string
	err := s.Pool.QueryRow(ctx, `
		SELECT src.id, src.source_id, src.terms_url, src.license, src.applicable_brands, src.applicable_models, src.applicable_firmware_families, src.applicable_firmware_versions, src.allow_external_processing, src.visibility, src.owner_id, src.review_status, src.knowledge_layer,
		       d.id, d.source_id, d.document_type, d.file_media_type, d.language, d.created_at,
		       r.id, r.document_id, r.revision, r.content_sha256, r.object_key, r.status, r.parser_version, r.applicable_models, r.applicable_firmware_families, r.applicable_firmware_versions, r.index_batch_id, r.failure_reason, r.created_at, r.updated_at, r.knowledge_layer
		FROM document_revisions r
		JOIN knowledge_documents d ON d.id = r.document_id
		JOIN knowledge_sources src ON src.id = d.source_id
		WHERE r.id = $1 AND r.status <> 'revoked' AND (r.snapshot_payload_sha256 IS NULL OR r.status = 'active') AND src.review_status = 'approved'
		  AND (src.visibility = 'public' OR (src.visibility = 'internal' AND $2 IN ('support_agent', 'admin')) OR (src.visibility = 'private' AND src.owner_id = $3))`,
		revisionID, string(actor.Role), actor.ID).Scan(
		&source.Source.ID, &source.Source.SourceID, &source.Source.TermsURL, &source.Source.License, &sourceBrands, &sourceModels, &sourceFirmwareFamilies, &sourceFirmwareVersions, &source.Source.AllowExternalProcessing, &visibility, &ownerID, &reviewStatus, &sourceLayer,
		&source.Document.ID, &source.Document.SourceID, &source.Document.DocumentType, &source.Document.FileMediaType, &source.Document.Language, &source.Document.CreatedAt,
		&source.Revision.ID, &source.Revision.DocumentID, &source.Revision.Revision, &source.Revision.ContentSHA256, &source.Revision.ObjectKey, &revisionStatus, &source.Revision.ParserVersion, &revisionModels, &revisionFirmwareFamilies, &revisionFirmwareVersions, &source.Revision.IndexBatchID, &source.Revision.FailureReason, &source.Revision.CreatedAt, &source.Revision.UpdatedAt, &revisionLayer)
	if errors.Is(err, pgx.ErrNoRows) {
		return application.KnowledgeRevisionContext{}, domain.ErrNotFound
	}
	if err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	source.Source.Visibility = knowledge.Visibility(visibility)
	source.Source.ReviewStatus = knowledge.ReviewStatus(reviewStatus)
	source.Source.KnowledgeLayer = knowledge.KnowledgeLayer(sourceLayer)
	source.Revision.Status = knowledge.RevisionStatus(revisionStatus)
	source.Revision.KnowledgeLayer = knowledge.KnowledgeLayer(revisionLayer)
	if ownerID.Valid {
		owner := uuid.UUID(ownerID.Bytes)
		source.Source.OwnerID = &owner
	}
	if err := json.Unmarshal(sourceBrands, &source.Source.ApplicableBrands); err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	if err := json.Unmarshal(sourceModels, &source.Source.ApplicableModels); err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	if err := json.Unmarshal(sourceFirmwareFamilies, &source.Source.ApplicableFirmwareFamilies); err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	if err := json.Unmarshal(sourceFirmwareVersions, &source.Source.ApplicableFirmwareVersions); err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	if err := json.Unmarshal(revisionModels, &source.Revision.ApplicableModels); err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	if err := json.Unmarshal(revisionFirmwareFamilies, &source.Revision.ApplicableFirmwareFamilies); err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	if err := json.Unmarshal(revisionFirmwareVersions, &source.Revision.ApplicableFirmwareVersions); err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	return source, nil
}

type knowledgeRowScanner interface {
	Scan(dest ...any) error
}

func scanKnowledgeContext(row knowledgeRowScanner) (application.KnowledgeRevisionContext, error) {
	var value application.KnowledgeRevisionContext
	var sourceModels, sourceBrands, sourceFirmwareFamilies, sourceFirmwareVersions, revisionModels, revisionFirmwareFamilies, revisionFirmwareVersions []byte
	var visibility, reviewStatus, revisionStatus, sourceLayer, revisionLayer string
	var ownerID, reviewerID pgtype.UUID
	var reviewedAt pgtype.Timestamptz
	err := row.Scan(
		&value.Source.ID, &value.Source.SourceID, &value.Source.Title, &value.Source.Publisher, &value.Source.CanonicalURL, &value.Source.TermsURL, &value.Source.RetrievedAt, &value.Source.Revision, &value.Source.License, &value.Source.AllowedUse, &value.Source.ContentSHA256, &sourceBrands, &sourceModels, &sourceFirmwareFamilies, &sourceFirmwareVersions, &value.Source.AllowExternalProcessing, &visibility, &ownerID, &reviewStatus, &reviewerID, &reviewedAt, &value.Source.Notes, &value.Source.CreatedAt, &sourceLayer,
		&value.Document.ID, &value.Document.SourceID, &value.Document.DocumentType, &value.Document.FileMediaType, &value.Document.Language, &value.Document.CreatedAt,
		&value.Revision.ID, &value.Revision.DocumentID, &value.Revision.Revision, &value.Revision.ContentSHA256, &value.Revision.ObjectKey, &revisionStatus, &value.Revision.ParserVersion, &revisionModels, &revisionFirmwareFamilies, &revisionFirmwareVersions, &value.Revision.IndexBatchID, &value.Revision.FailureReason, &value.Revision.CreatedAt, &value.Revision.UpdatedAt, &revisionLayer,
	)
	if err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	value.Source.Visibility = knowledge.Visibility(visibility)
	value.Source.ReviewStatus = knowledge.ReviewStatus(reviewStatus)
	value.Source.KnowledgeLayer = knowledge.KnowledgeLayer(sourceLayer)
	value.Revision.Status = knowledge.RevisionStatus(revisionStatus)
	value.Revision.KnowledgeLayer = knowledge.KnowledgeLayer(revisionLayer)
	if ownerID.Valid {
		owner := uuid.UUID(ownerID.Bytes)
		value.Source.OwnerID = &owner
	}
	if reviewerID.Valid {
		reviewer := uuid.UUID(reviewerID.Bytes)
		value.Source.ReviewerID = &reviewer
	}
	if reviewedAt.Valid {
		reviewed := reviewedAt.Time
		value.Source.ReviewedAt = &reviewed
	}
	if err := json.Unmarshal(sourceBrands, &value.Source.ApplicableBrands); err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	if err := json.Unmarshal(sourceModels, &value.Source.ApplicableModels); err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	if err := json.Unmarshal(sourceFirmwareFamilies, &value.Source.ApplicableFirmwareFamilies); err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	if err := json.Unmarshal(sourceFirmwareVersions, &value.Source.ApplicableFirmwareVersions); err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	if err := json.Unmarshal(revisionModels, &value.Revision.ApplicableModels); err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	if err := json.Unmarshal(revisionFirmwareFamilies, &value.Revision.ApplicableFirmwareFamilies); err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	if err := json.Unmarshal(revisionFirmwareVersions, &value.Revision.ApplicableFirmwareVersions); err != nil {
		return application.KnowledgeRevisionContext{}, err
	}
	return value, nil
}

func knowledgeContextQuery() string {
	return `
		SELECT src.id, src.source_id, src.title, src.publisher, src.canonical_url, src.terms_url, src.retrieved_at, src.revision, src.license, src.allowed_use, src.content_sha256, src.applicable_brands, src.applicable_models, src.applicable_firmware_families, src.applicable_firmware_versions, src.allow_external_processing, src.visibility, src.owner_id, src.review_status, src.reviewer_id, src.reviewed_at, src.notes, src.created_at, src.knowledge_layer,
		       d.id, d.source_id, d.document_type, d.file_media_type, d.language, d.created_at,
		       r.id, r.document_id, r.revision, r.content_sha256, r.object_key, r.status, r.parser_version, r.applicable_models, r.applicable_firmware_families, r.applicable_firmware_versions, r.index_batch_id, r.failure_reason, r.created_at, r.updated_at, r.knowledge_layer
		FROM document_revisions r
		JOIN knowledge_documents d ON d.id = r.document_id
		JOIN knowledge_sources src ON src.id = d.source_id`
}

func (s *Store) GetKnowledgeRevisionAdmin(ctx context.Context, _ identity.User, revisionID uuid.UUID) (application.KnowledgeRevisionContext, error) {
	row := s.Pool.QueryRow(ctx, knowledgeContextQuery()+` WHERE r.id = $1`, revisionID)
	value, err := scanKnowledgeContext(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return application.KnowledgeRevisionContext{}, domain.ErrNotFound
	}
	return value, err
}

func (s *Store) ListKnowledgeSources(ctx context.Context, _ identity.User, query application.KnowledgeSourceListQuery) (application.KnowledgeSourceList, error) {
	status := any(nil)
	if query.ReviewStatus != nil {
		status = string(*query.ReviewStatus)
	}
	var afterCreated any
	var afterID any
	if query.After != nil {
		afterCreated = query.After.CreatedAt
		afterID = query.After.ID
	}
	rows, err := s.Pool.Query(ctx, knowledgeContextQuery()+` WHERE ($1::text IS NULL OR src.review_status = $1) AND ($2::timestamptz IS NULL OR (src.created_at, src.id) < ($2, $3)) ORDER BY src.created_at DESC, src.id DESC LIMIT $4`, status, afterCreated, afterID, query.Limit+1)
	if err != nil {
		return application.KnowledgeSourceList{}, err
	}
	defer rows.Close()
	items := make([]application.KnowledgeRevisionContext, 0)
	for rows.Next() {
		value, scanErr := scanKnowledgeContext(rows)
		if scanErr != nil {
			return application.KnowledgeSourceList{}, scanErr
		}
		items = append(items, value)
	}
	if err := rows.Err(); err != nil {
		return application.KnowledgeSourceList{}, err
	}
	result := application.KnowledgeSourceList{Items: items}
	if int64(len(items)) > query.Limit {
		result.Items = items[:query.Limit]
		last := result.Items[len(result.Items)-1].Source
		result.NextCursor = &application.KnowledgeSourceCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	return result, nil
}

func (s *Store) GetKnowledgeSource(ctx context.Context, _ identity.User, sourceID string) ([]application.KnowledgeRevisionContext, error) {
	rows, err := s.Pool.Query(ctx, knowledgeContextQuery()+` WHERE src.source_id = $1 ORDER BY src.created_at DESC, src.id DESC`, sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]application.KnowledgeRevisionContext, 0)
	for rows.Next() {
		value, scanErr := scanKnowledgeContext(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, value)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, domain.ErrNotFound
	}
	return items, nil
}

func (s *Store) StartKnowledgeRevision(ctx context.Context, _ identity.User, revisionID uuid.UUID, now time.Time, entry audit.Entry) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	var status, payload string
	if err := tx.QueryRow(ctx, `SELECT status, COALESCE(snapshot_payload_sha256, '') FROM document_revisions WHERE id = $1 FOR UPDATE`, revisionID).Scan(&status, &payload); errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	} else if err != nil {
		return err
	}
	if payload != s.snapshotPayload {
		return domain.ErrConflict
	}
	revision := knowledge.DocumentRevision{ID: revisionID, Status: knowledge.RevisionStatus(status), CreatedAt: now, UpdatedAt: now}
	if err := revision.Transition(knowledge.RevisionProcessing, now); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE document_revisions SET status = $1, failure_reason = '', updated_at = $2 WHERE id = $3`, revision.Status, now.UTC(), revisionID); err != nil {
		return err
	}
	if err := insertAudit(ctx, tx, entry); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// OldestParseWaitSeconds measures the time a job has been ready to run.
func (s *Store) OldestParseWaitSeconds(ctx context.Context) (float64, error) {
	var seconds float64
	err := s.Pool.QueryRow(ctx, `
		SELECT COALESCE(EXTRACT(EPOCH FROM now() - MIN(GREATEST(created_at, scheduled_at))), 0)::float8
		FROM river_job
		WHERE queue = 'knowledge_parse' AND state IN ('available', 'scheduled', 'retryable')
		  AND GREATEST(created_at, scheduled_at) <= now()
	`).Scan(&seconds)
	return seconds, err
}

func (s *Store) CommitKnowledgeRevision(ctx context.Context, command application.KnowledgeCommitCommand) (bool, error) {
	if command.RevisionID == uuid.Nil || strings.TrimSpace(command.RequestHash) == "" || strings.TrimSpace(command.IdempotencyKey) == "" {
		return false, domain.ErrValidation
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer rollback(ctx, tx)
	if err := acquireIdempotencyLock(ctx, tx, command.Actor.ID, "knowledge_revision_commit", command.IdempotencyKey); err != nil {
		return false, err
	}
	var existingHash string
	err = tx.QueryRow(ctx, `SELECT request_hash FROM idempotency_records WHERE actor_id = $1 AND action = $2 AND idempotency_key = $3 FOR UPDATE`, command.Actor.ID, "knowledge_revision_commit", command.IdempotencyKey).Scan(&existingHash)
	if err == nil {
		if existingHash != command.RequestHash {
			return false, domain.ErrIdempotencyConflict
		}
		return true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	var revision knowledge.DocumentRevision
	var status, payload string
	var applicableModels []byte
	err = tx.QueryRow(ctx, `SELECT id, document_id, revision, content_sha256, object_key, status, parser_version, applicable_models, index_batch_id, failure_reason, created_at, updated_at, COALESCE(snapshot_payload_sha256, '') FROM document_revisions WHERE id = $1 FOR UPDATE`, command.RevisionID).Scan(&revision.ID, &revision.DocumentID, &revision.Revision, &revision.ContentSHA256, &revision.ObjectKey, &status, &revision.ParserVersion, &applicableModels, &revision.IndexBatchID, &revision.FailureReason, &revision.CreatedAt, &revision.UpdatedAt, &payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, domain.ErrNotFound
	}
	if err != nil {
		return false, err
	}
	revision.Status = knowledge.RevisionStatus(status)
	if err := json.Unmarshal(applicableModels, &revision.ApplicableModels); err != nil {
		return false, err
	}
	if revision.Status != knowledge.RevisionProcessing || payload != s.snapshotPayload {
		return false, domain.ErrConflict
	}
	if err := command.ValidateParsedAgainst(revision); err != nil {
		return false, err
	}
	if command.FinalStatus != knowledge.RevisionActive && command.FinalStatus != knowledge.RevisionNeedsReview {
		return false, domain.ErrValidation
	}
	if strings.TrimSpace(command.IndexBatchID) == "" {
		return false, domain.ErrValidation
	}
	if err := revision.Transition(command.FinalStatus, command.Now); err != nil {
		return false, err
	}
	revision.ParserVersion = command.Parsed.ParserVersion
	revision.IndexBatchID = command.IndexBatchID
	revision.FailureReason = ""
	if _, err := tx.Exec(ctx, `DELETE FROM document_embeddings WHERE chunk_id IN (SELECT id FROM document_chunks WHERE revision_id = $1)`, revision.ID); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM document_chunks WHERE revision_id = $1`, revision.ID); err != nil {
		return false, err
	}
	for _, chunk := range command.Parsed.Chunks {
		models, marshalErr := json.Marshal(chunk.ApplicableModels)
		if marshalErr != nil {
			return false, marshalErr
		}
		if _, err := tx.Exec(ctx, `INSERT INTO document_chunks (id, revision_id, chunk_index, title, section, page, content, content_hash, language, parser_version, applicable_models) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`, chunk.ID, chunk.RevisionID, chunk.ChunkIndex, chunk.Title, chunk.Section, chunk.Page, chunk.Content, chunk.ContentHash, chunk.Language, chunk.ParserVersion, models); err != nil {
			return false, translateDBError(err)
		}
	}
	for _, embedding := range command.Parsed.Embeddings {
		if _, err := tx.Exec(ctx, `INSERT INTO document_embeddings (id, chunk_id, model, model_version, dimensions, embedding, batch_id, normalized, is_active, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, true, $9)`, uuid.New(), embedding.ChunkID, embedding.Model, embedding.ModelVersion, embedding.Dimensions, pgvector.NewVector(embedding.Vector), embedding.BatchID, embedding.Normalized, embedding.CreatedAt); err != nil {
			return false, translateDBError(err)
		}
	}
	models, err := json.Marshal(revision.ApplicableModels)
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE document_revisions SET status = $1, parser_version = $2, applicable_models = $3, index_batch_id = $4, failure_reason = '', updated_at = $5 WHERE id = $6`, revision.Status, revision.ParserVersion, models, revision.IndexBatchID, revision.UpdatedAt, revision.ID); err != nil {
		return false, err
	}
	if err := insertAudit(ctx, tx, command.Audit); err != nil {
		return false, err
	}
	response, err := json.Marshal(struct {
		RevisionID uuid.UUID `json:"revisionId"`
		Status     string    `json:"status"`
	}{revision.ID, string(revision.Status)})
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO idempotency_records (id, actor_id, action, object_id, idempotency_key, request_hash, response_json, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, uuid.New(), command.Actor.ID, "knowledge_revision_commit", revision.ID, command.IdempotencyKey, command.RequestHash, response, command.Now); err != nil {
		return false, translateDBError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return false, nil
}

func (s *Store) FailKnowledgeRevision(ctx context.Context, _ identity.User, revisionID uuid.UUID, status knowledge.RevisionStatus, reason string, now time.Time, entry audit.Entry) error {
	if status != knowledge.RevisionFailed && status != knowledge.RevisionNeedsReview {
		return domain.ErrValidation
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	var current string
	if err := tx.QueryRow(ctx, `SELECT status FROM document_revisions WHERE id = $1 FOR UPDATE`, revisionID).Scan(&current); errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	} else if err != nil {
		return err
	}
	revision := knowledge.DocumentRevision{ID: revisionID, Status: knowledge.RevisionStatus(current), CreatedAt: now, UpdatedAt: now}
	if err := revision.Transition(status, now); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE document_revisions SET status = $1, failure_reason = $2, updated_at = $3 WHERE id = $4`, revision.Status, strings.TrimSpace(reason), now.UTC(), revisionID); err != nil {
		return err
	}
	if err := insertAudit(ctx, tx, entry); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) RevokeKnowledgeRevision(ctx context.Context, _ identity.User, revisionID uuid.UUID, now time.Time, entry audit.Entry) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	var current string
	if err := tx.QueryRow(ctx, `SELECT status FROM document_revisions WHERE id = $1 FOR UPDATE`, revisionID).Scan(&current); errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	} else if err != nil {
		return err
	}
	revision := knowledge.DocumentRevision{ID: revisionID, Status: knowledge.RevisionStatus(current), CreatedAt: now, UpdatedAt: now}
	if err := revision.Transition(knowledge.RevisionRevoked, now); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE document_revisions SET status = $1, updated_at = $2 WHERE id = $3`, revision.Status, now.UTC(), revisionID); err != nil {
		return err
	}
	if err := insertAudit(ctx, tx, entry); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) RetryKnowledgeRevision(ctx context.Context, command application.KnowledgeRetryCommand) error {
	if command.RevisionID == uuid.Nil || strings.TrimSpace(command.IdempotencyKey) == "" || strings.TrimSpace(command.RequestHash) == "" {
		return domain.ErrValidation
	}
	if err := command.Args.Validate(); err != nil {
		return err
	}
	if s.knowledgeTaskInserter == nil {
		return fmt.Errorf("%w: knowledge task inserter is not configured", domain.ErrDependency)
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	if err := acquireIdempotencyLock(ctx, tx, command.Actor.ID, "knowledge_revision_retry", command.IdempotencyKey); err != nil {
		return err
	}
	var existingHash string
	err = tx.QueryRow(ctx, `SELECT request_hash FROM idempotency_records WHERE actor_id = $1 AND action = $2 AND idempotency_key = $3 FOR UPDATE`, command.Actor.ID, "knowledge_revision_retry", command.IdempotencyKey).Scan(&existingHash)
	if err == nil {
		if existingHash != command.RequestHash {
			return domain.ErrIdempotencyConflict
		}
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var current string
	if err := tx.QueryRow(ctx, `SELECT status FROM document_revisions WHERE id = $1 AND snapshot_payload_sha256 IS NULL FOR UPDATE`, command.RevisionID).Scan(&current); errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	} else if err != nil {
		return err
	}
	revision := knowledge.DocumentRevision{ID: command.RevisionID, Status: knowledge.RevisionStatus(current), CreatedAt: command.Now, UpdatedAt: command.Now}
	if revision.Status != knowledge.RevisionFailed && revision.Status != knowledge.RevisionNeedsReview {
		return domain.ErrConflict
	}
	if err := revision.Transition(knowledge.RevisionProcessing, command.Now); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE document_revisions SET status = $1, failure_reason = '', updated_at = $2 WHERE id = $3`, revision.Status, command.Now.UTC(), command.RevisionID); err != nil {
		return err
	}
	if err := insertAudit(ctx, tx, command.Audit); err != nil {
		return err
	}
	if _, err := s.knowledgeTaskInserter.EnqueueKnowledgeRevisionParseTx(ctx, tx, command.Args); err != nil {
		return err
	}
	response, err := json.Marshal(struct {
		RevisionID uuid.UUID `json:"revisionId"`
		Status     string    `json:"status"`
	}{command.RevisionID, string(revision.Status)})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO idempotency_records (id, actor_id, action, object_id, idempotency_key, request_hash, response_json, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, uuid.New(), command.Actor.ID, "knowledge_revision_retry", command.RevisionID, command.IdempotencyKey, command.RequestHash, response, command.Now); err != nil {
		return translateDBError(err)
	}
	return tx.Commit(ctx)
}

func (s *Store) RevokeKnowledgeRevisionIdempotent(ctx context.Context, command application.KnowledgeRevokeCommand) error {
	if command.RevisionID == uuid.Nil || strings.TrimSpace(command.IdempotencyKey) == "" || strings.TrimSpace(command.RequestHash) == "" {
		return domain.ErrValidation
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	if err := acquireIdempotencyLock(ctx, tx, command.Actor.ID, "knowledge_revision_revoke", command.IdempotencyKey); err != nil {
		return err
	}
	var existingHash string
	err = tx.QueryRow(ctx, `SELECT request_hash FROM idempotency_records WHERE actor_id = $1 AND action = $2 AND idempotency_key = $3 FOR UPDATE`, command.Actor.ID, "knowledge_revision_revoke", command.IdempotencyKey).Scan(&existingHash)
	if err == nil {
		if existingHash != command.RequestHash {
			return domain.ErrIdempotencyConflict
		}
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var current string
	if err := tx.QueryRow(ctx, `SELECT status FROM document_revisions WHERE id = $1 FOR UPDATE`, command.RevisionID).Scan(&current); errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	} else if err != nil {
		return err
	}
	revision := knowledge.DocumentRevision{ID: command.RevisionID, Status: knowledge.RevisionStatus(current), CreatedAt: command.Now, UpdatedAt: command.Now}
	if err := revision.Transition(knowledge.RevisionRevoked, command.Now); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE document_revisions SET status = $1, updated_at = $2 WHERE id = $3`, revision.Status, command.Now.UTC(), command.RevisionID); err != nil {
		return err
	}
	if err := insertAudit(ctx, tx, command.Audit); err != nil {
		return err
	}
	response, err := json.Marshal(struct {
		RevisionID uuid.UUID `json:"revisionId"`
		Status     string    `json:"status"`
	}{command.RevisionID, string(revision.Status)})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO idempotency_records (id, actor_id, action, object_id, idempotency_key, request_hash, response_json, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, uuid.New(), command.Actor.ID, "knowledge_revision_revoke", command.RevisionID, command.IdempotencyKey, command.RequestHash, response, command.Now); err != nil {
		return translateDBError(err)
	}
	return tx.Commit(ctx)
}

func (s *Store) GetKnowledgeObject(ctx context.Context, actor identity.User, revisionID uuid.UUID) (string, error) {
	var objectKey string
	err := s.Pool.QueryRow(ctx, `
		SELECT r.object_key
		FROM document_revisions r
		JOIN knowledge_documents d ON d.id = r.document_id
		JOIN knowledge_sources src ON src.id = d.source_id
		WHERE r.id = $1 AND r.status <> 'revoked' AND (r.snapshot_payload_sha256 IS NULL OR r.status = 'active') AND r.object_key <> '' AND src.review_status = 'approved'
		  AND (src.visibility = 'public' OR (src.visibility = 'internal' AND $2 IN ('support_agent', 'admin')) OR (src.visibility = 'private' AND src.owner_id = $3))`, revisionID, string(actor.Role), actor.ID).Scan(&objectKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", domain.ErrNotFound
	}
	return objectKey, err
}

func (s *Store) ValidateKnowledgeCitation(ctx context.Context, actor identity.User, citation application.KnowledgeCitation) error {
	var exists bool
	err := s.Pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM document_revisions r
			JOIN knowledge_documents d ON d.id = r.document_id
			JOIN knowledge_sources src ON src.id = d.source_id
			JOIN document_chunks c ON c.revision_id = r.id
			WHERE r.id = $1 AND d.id = $2 AND r.status = 'active' AND src.review_status = 'approved'
			  AND c.section = $3 AND strpos(c.content, $4) > 0 AND src.canonical_url = $5
			  AND (src.visibility = 'public' OR (src.visibility = 'internal' AND $6 IN ('support_agent', 'admin')) OR (src.visibility = 'private' AND src.owner_id = $7))
		)`, citation.RevisionID, citation.DocumentID, citation.Section, citation.Excerpt, citation.SourceURL, string(actor.Role), actor.ID).Scan(&exists)
	if err != nil {
		return err
	}
	if !exists {
		return domain.ErrNotFound
	}
	return nil
}

func (s *Store) SearchKnowledge(ctx context.Context, actor identity.User, query knowledge.SearchQuery) ([]knowledge.SearchHit, error) {
	limit := query.Limit
	if limit == 0 {
		limit = 10
	}
	query.Limit = limit
	if err := query.Validate(); err != nil {
		return nil, err
	}
	// Punctuation that resembles SQL syntax is not useful as a knowledge
	// search term. PostgreSQL's plainto_tsquery would otherwise discard the
	// punctuation and turn input such as "' OR 1=1 --" into a broad numeric
	// query. The query remains parameterized, but returning no candidates is a
	// safer and more predictable boundary for injection-shaped input.
	if len(query.Embedding) == 0 && looksLikeSQLSearchText(query.Text) {
		return []knowledge.SearchHit{}, nil
	}
	keywordText := strings.TrimSpace(query.KeywordText)
	if keywordText == "" {
		keywordText = strings.TrimSpace(query.Text)
	}
	args := []any{keywordText, limit, actor.ID, string(actor.Role)}
	filters := []string{
		"src.review_status = 'approved'",
		"r.status = 'active'",
		"(src.visibility = 'public' OR (src.visibility = 'internal' AND $4 IN ('support_agent', 'admin')) OR (src.visibility = 'private' AND src.owner_id = $3))",
	}
	filters = append(filters, s.snapshotRevisionFilter(&args))
	argNumber := len(args) + 1
	if len(query.SourceBindings) > 0 {
		bindings, err := json.Marshal(query.SourceBindings)
		if err != nil {
			return nil, err
		}
		filters = append(filters, fmt.Sprintf(`EXISTS (
			SELECT 1 FROM jsonb_to_recordset($%d::jsonb)
				AS bound(source_id text, revision text, chunk_id text, chunk_sha256 text)
			WHERE bound.source_id = src.source_id AND bound.revision = r.revision
				AND (bound.chunk_id = '' OR (c.id::text = bound.chunk_id AND c.content_hash = bound.chunk_sha256))
		)`, argNumber))
		args = append(args, bindings)
		argNumber++
		filters = append(filters, fmt.Sprintf(`(COALESCE(jsonb_typeof(c.applicable_models), 'null') <> 'array'
			OR c.applicable_models = '[]'::jsonb OR EXISTS (
				SELECT 1 FROM jsonb_array_elements_text(c.applicable_models) AS item(model)
				WHERE lower(item.model) = lower($%d)
			))`, argNumber))
		args = append(args, query.Model)
		argNumber++
	}
	if query.RevisionUpdatedBefore != nil {
		filters = append(filters, fmt.Sprintf("r.updated_at <= $%d", argNumber))
		args = append(args, query.RevisionUpdatedBefore.UTC())
		argNumber++
	}
	if strings.TrimSpace(query.DocumentType) != "" {
		filters = append(filters, fmt.Sprintf("d.document_type = $%d", argNumber))
		args = append(args, strings.TrimSpace(query.DocumentType))
		argNumber++
	}
	if strings.TrimSpace(query.Language) != "" {
		filters = append(filters, fmt.Sprintf("d.language = $%d", argNumber))
		args = append(args, strings.TrimSpace(query.Language))
		argNumber++
	}
	if strings.TrimSpace(query.Revision) != "" {
		filters = append(filters, fmt.Sprintf("r.revision = $%d", argNumber))
		args = append(args, strings.TrimSpace(query.Revision))
		argNumber++
	}
	if query.RevisionID != uuid.Nil {
		filters = append(filters, fmt.Sprintf("r.id = $%d", argNumber))
		args = append(args, query.RevisionID)
		argNumber++
	}
	if query.ChunkID != uuid.Nil {
		filters = append(filters, fmt.Sprintf("c.id = $%d", argNumber))
		args = append(args, query.ChunkID)
		argNumber++
	}
	if query.KnowledgeLayer != "" {
		filters = append(filters, fmt.Sprintf("COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(src.knowledge_layer, ''), 'exact_model') = $%d", argNumber))
		args = append(args, string(query.KnowledgeLayer))
		argNumber++
	}
	if strings.TrimSpace(query.Section) != "" {
		filters = append(filters, fmt.Sprintf("c.section = $%d", argNumber))
		args = append(args, strings.TrimSpace(query.Section))
		argNumber++
	}
	if query.Page != nil {
		filters = append(filters, fmt.Sprintf("c.page = $%d", argNumber))
		args = append(args, *query.Page)
		argNumber++
	}
	if strings.TrimSpace(query.FaultCode) != "" {
		filters = append(filters, fmt.Sprintf("(strpos(lower(c.content), lower($%d)) > 0 OR strpos(lower(c.section), lower($%d)) > 0)", argNumber, argNumber))
		args = append(args, strings.TrimSpace(query.FaultCode))
		argNumber++
	}
	if strings.TrimSpace(query.Brand) != "" {
		brandJSON, err := json.Marshal([]string{strings.TrimSpace(query.Brand)})
		if err != nil {
			return nil, err
		}
		brandFilter := fmt.Sprintf("(src.applicable_brands @> $%d::jsonb OR src.applicable_brands = '[]'::jsonb", argNumber)
		if query.ProductModelID != uuid.Nil {
			brandFilter += " OR (COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(src.knowledge_layer, ''), 'exact_model') IN ('firmware_ecosystem', 'generic_repair') AND (src.applicable_brands IS NULL OR jsonb_typeof(src.applicable_brands) = 'null'))"
		}
		filters = append(filters, brandFilter+")")
		args = append(args, brandJSON)
		argNumber++
	}
	if strings.TrimSpace(query.Model) != "" {
		modelJSON, err := json.Marshal([]string{strings.TrimSpace(query.Model)})
		if err != nil {
			return nil, err
		}
		modelFilter := fmt.Sprintf("(src.applicable_models @> $%d::jsonb OR r.applicable_models @> $%d::jsonb OR c.applicable_models @> $%d::jsonb OR src.applicable_models = '[]'::jsonb AND r.applicable_models = '[]'::jsonb AND c.applicable_models = '[]'::jsonb", argNumber, argNumber, argNumber)
		if query.ProductModelID != uuid.Nil {
			modelFilter += " OR (COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(src.knowledge_layer, ''), 'exact_model') IN ('firmware_ecosystem', 'generic_repair') AND (src.applicable_models IS NULL OR jsonb_typeof(src.applicable_models) = 'null') AND (r.applicable_models IS NULL OR jsonb_typeof(r.applicable_models) = 'null') AND (c.applicable_models IS NULL OR jsonb_typeof(c.applicable_models) = 'null'))"
		}
		filters = append(filters, modelFilter+")")
		args = append(args, modelJSON)
		argNumber++
	}
	if strings.TrimSpace(query.FirmwareFamily) != "" {
		firmwareJSON, err := json.Marshal([]string{strings.ToLower(strings.TrimSpace(query.FirmwareFamily))})
		if err != nil {
			return nil, err
		}
		filters = append(filters, fmt.Sprintf("(src.applicable_firmware_families = '[]'::jsonb OR src.applicable_firmware_families @> $%d::jsonb) AND (r.applicable_firmware_families = '[]'::jsonb OR r.applicable_firmware_families @> $%d::jsonb)", argNumber, argNumber))
		args = append(args, firmwareJSON)
		argNumber++
	}
	if query.ProductModelID != uuid.Nil {
		filters = append(filters, fmt.Sprintf("(COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(src.knowledge_layer, ''), 'exact_model') IN ('firmware_ecosystem', 'generic_repair') OR EXISTS (SELECT 1 FROM knowledge_revision_models scoped_model WHERE scoped_model.revision_id = r.id AND scoped_model.product_model_id = $%d) OR src.applicable_models @> $%d::jsonb OR r.applicable_models @> $%d::jsonb OR c.applicable_models @> $%d::jsonb)", argNumber, argNumber+1, argNumber+1, argNumber+1))
		args = append(args, query.ProductModelID)
		modelJSON, err := json.Marshal([]string{strings.TrimSpace(query.Model)})
		if err != nil {
			return nil, err
		}
		args = append(args, modelJSON)
		argNumber += 2
	} else if strings.TrimSpace(query.Brand) != "" || strings.TrimSpace(query.Model) != "" {
		// Generic firmware/repair material is only a permitted fallback after
		// the caller has resolved a canonical product model. Do not return it
		// for an unknown brand/model query, where it would look like evidence
		// for the wrong device.
		filters = append(filters, "NOT (COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(src.knowledge_layer, ''), 'exact_model') IN ('firmware_ecosystem', 'generic_repair') AND (COALESCE(jsonb_typeof(src.applicable_brands), 'null') <> 'array' OR src.applicable_brands = '[]'::jsonb) AND (COALESCE(jsonb_typeof(src.applicable_models), 'null') <> 'array' OR src.applicable_models = '[]'::jsonb) AND (COALESCE(jsonb_typeof(r.applicable_models), 'null') <> 'array' OR r.applicable_models = '[]'::jsonb) AND (COALESCE(jsonb_typeof(c.applicable_models), 'null') <> 'array' OR c.applicable_models = '[]'::jsonb))")
	}
	if query.ExternalEgressOnly {
		// The source-level permission remains the compatibility path. The
		// catalog exception is deliberately narrower: callers must provide a
		// resolved catalog ID plus a non-empty brand/model query, the source must
		// be public (the visibility filter above still protects other callers),
		// and at least one source/revision/chunk model scope must match the
		// requested model. Empty arrays and generic unbound material do not pass.
		if query.ProductModelID == uuid.Nil || strings.TrimSpace(query.Brand) == "" || strings.TrimSpace(query.Model) == "" {
			filters = append(filters, "src.allow_external_processing = true")
		} else {
			catalogModelArg := argNumber
			args = append(args, query.ProductModelID)
			argNumber++
			catalogBrandArg := argNumber
			args = append(args, strings.TrimSpace(query.Brand))
			argNumber++
			catalogModelNameArg := argNumber
			args = append(args, strings.TrimSpace(query.Model))
			argNumber++
			modelJSON, err := json.Marshal([]string{strings.TrimSpace(query.Model)})
			if err != nil {
				return nil, err
			}
			modelScopeArg := argNumber
			args = append(args, modelJSON)
			argNumber++
			filters = append(filters, fmt.Sprintf("(src.allow_external_processing = true OR (src.visibility = 'public' AND EXISTS (SELECT 1 FROM product_models catalog_model WHERE catalog_model.id = $%d AND catalog_model.status <> 'retired' AND lower(catalog_model.brand) = lower($%d) AND (lower(catalog_model.model) = lower($%d) OR lower(catalog_model.family) = lower($%d) OR catalog_model.aliases @> jsonb_build_array($%d::text))) AND (EXISTS (SELECT 1 FROM knowledge_revision_models scoped_model WHERE scoped_model.revision_id = r.id AND scoped_model.product_model_id = $%d) OR src.applicable_models @> $%d::jsonb OR r.applicable_models @> $%d::jsonb OR c.applicable_models @> $%d::jsonb)))", catalogModelArg, catalogBrandArg, catalogModelNameArg, catalogModelNameArg, catalogModelNameArg, catalogModelArg, modelScopeArg, modelScopeArg, modelScopeArg))
		}
	}
	vectorPlaceholder := 0
	embeddingModelPlaceholder := 0
	embeddingModelVersionPlaceholder := 0
	if len(query.Embedding) > 0 {
		vectorPlaceholder = argNumber
		args = append(args, pgvector.NewVector(query.Embedding))
		argNumber++
		embeddingModelPlaceholder = argNumber
		args = append(args, strings.TrimSpace(query.EmbeddingModel))
		argNumber++
		embeddingModelVersionPlaceholder = argNumber
		args = append(args, strings.TrimSpace(query.EmbeddingModelVersion))
		argNumber++
	}
	where := strings.Join(filters, " AND ")
	candidateLimit := limit * 4
	if candidateLimit < 20 {
		candidateLimit = 20
	}
	if candidateLimit > 200 {
		candidateLimit = 200
	}
	args[1] = candidateLimit
	hasText := strings.TrimSpace(query.Text) != ""
	hasVector := vectorPlaceholder != 0
	ctes := []string{fmt.Sprintf(`filtered AS (
		SELECT c.id AS chunk_id, c.chunk_index, c.revision_id, d.id AS document_id, d.document_type, d.language,
		       src.source_id, src.applicable_brands, src.applicable_models AS source_models,
		       src.applicable_firmware_families AS source_firmware_families, src.applicable_firmware_versions AS source_firmware_versions,
		       r.applicable_models AS revision_models, r.applicable_firmware_families AS revision_firmware_families, r.applicable_firmware_versions AS revision_firmware_versions, c.applicable_models AS chunk_models,
		       c.title, c.section, c.page, c.content, c.content_hash, c.parser_version,
		       src.canonical_url, r.revision, src.license, src.allow_external_processing, src.visibility, r.parser_version AS revision_parser_version,
		       COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(src.knowledge_layer, ''), 'exact_model') AS knowledge_layer,
		       c.search_vector
		FROM document_chunks c
		JOIN document_revisions r ON r.id = c.revision_id
		JOIN knowledge_documents d ON d.id = r.document_id
		JOIN knowledge_sources src ON src.id = d.source_id
		WHERE %s AND $1::text IS NOT NULL
	)`, where)}
	rankedParts := make([]string, 0, 2)
	if hasText || !hasVector {
		ctes = append(ctes, `keyword_query AS MATERIALIZED (
			SELECT plainto_tsquery('simple', $1) AS strict_query,
			       COALESCE(string_agg(quote_literal(term), ' | ')::tsquery, ''::tsquery) AS broad_query
			FROM (SELECT unnest(tsvector_to_array(to_tsvector('simple', $1))) AS term LIMIT 64) terms
		)`)
		keywordWhere := "($1 = '' OR search_vector @@ q.strict_query OR search_vector @@ q.broad_query OR strpos(lower(content), lower($1)) > 0)"
		if hasVector {
			keywordWhere = fmt.Sprintf("EXISTS (SELECT 1 FROM document_embeddings model_match WHERE model_match.chunk_id = filtered.chunk_id AND model_match.is_active AND model_match.model = $%d AND model_match.model_version = $%d) AND %s", embeddingModelPlaceholder, embeddingModelVersionPlaceholder, keywordWhere)
		}
		ctes = append(ctes, fmt.Sprintf(`keyword_ranked AS (
			SELECT chunk_id, row_number() OVER (
				ORDER BY (search_vector @@ q.strict_query) DESC,
				         ts_rank_cd(search_vector, q.strict_query) DESC,
				         ts_rank_cd(search_vector, q.broad_query) DESC, chunk_index, chunk_id
			) AS rank
			FROM filtered CROSS JOIN keyword_query q
			WHERE %s
			LIMIT $2
		)`, keywordWhere))
		rankedParts = append(rankedParts, "SELECT chunk_id, 1.0 / (60 + rank) AS score FROM keyword_ranked")
	}
	if hasVector {
		const vectorCandidateLimit = 40
		var annGuard string
		if limit <= 10 && (strings.TrimSpace(query.Revision) != "" || query.RevisionID != uuid.Nil) {
			// A small revision can be ranked exactly by the existing fallback.
			// Bound the probe by embedding rows, including repeated batches for a chunk.
			const exactRevisionEmbeddingLimit = 128
			annGuard = fmt.Sprintf(` AND EXISTS (
				SELECT 1 FROM filtered scope JOIN document_embeddings scoped_embedding USING (chunk_id)
				WHERE scoped_embedding.is_active AND scoped_embedding.model = $%d AND scoped_embedding.model_version = $%d
				LIMIT 1 OFFSET %d
			)`, embeddingModelPlaceholder, embeddingModelVersionPlaceholder, exactRevisionEmbeddingLimit)
		}
		ctes = append(ctes, fmt.Sprintf(`vector_candidates AS MATERIALIZED (
			SELECT e.chunk_id, e.embedding <=> $%d AS dist
			FROM document_embeddings e
			WHERE e.is_active AND e.model = $%d AND e.model_version = $%d
			  AND CASE WHEN e.chunk_id IN (SELECT chunk_id FROM filtered) THEN true ELSE false END%s
			ORDER BY e.embedding <=> $%d
			LIMIT %d
		)`, vectorPlaceholder, embeddingModelPlaceholder, embeddingModelVersionPlaceholder, annGuard, vectorPlaceholder, vectorCandidateLimit))
		// Keeping the membership check inside the index scan lets iterative
		// HNSW continue past ineligible nearest neighbors before LIMIT applies.
		// Exact search fills the final result window when ANN is skipped or
		// returns too few scoped chunks.
		ctes = append(ctes, fmt.Sprintf(`vector_indexed AS MATERIALIZED (
			SELECT f.chunk_id, f.chunk_index, MIN(vc.dist) AS dist
			FROM vector_candidates vc JOIN filtered f USING (chunk_id)
			GROUP BY f.chunk_id, f.chunk_index
		), vector_dedup AS (
			SELECT chunk_id, chunk_index, dist
			FROM vector_indexed WHERE (SELECT count(*) FROM vector_indexed) >= %d
			UNION ALL
			SELECT f.chunk_id, f.chunk_index, MIN(e.embedding <=> $%d) AS dist
			FROM filtered f JOIN document_embeddings e USING (chunk_id)
			WHERE (SELECT count(*) FROM vector_indexed) < %d
			  AND e.is_active AND e.model = $%d AND e.model_version = $%d
			GROUP BY f.chunk_id, f.chunk_index
		)`, limit, vectorPlaceholder, limit, embeddingModelPlaceholder, embeddingModelVersionPlaceholder))
		ctes = append(ctes, `vector_ranked AS (
			SELECT chunk_id,
			       row_number() OVER (ORDER BY dist, chunk_index, chunk_id) AS rank
			FROM vector_dedup
			ORDER BY dist, chunk_index, chunk_id
			LIMIT $2
		)`)
		rankedParts = append(rankedParts, "SELECT chunk_id, 1.0 / (60 + rank) AS score FROM vector_ranked")
	}
	if len(rankedParts) == 0 {
		return []knowledge.SearchHit{}, nil
	}
	ctes = append(ctes, fmt.Sprintf(`ranked AS (
		%s
	), merged AS (
		SELECT chunk_id, SUM(score) AS score
		FROM ranked
		GROUP BY chunk_id
		ORDER BY score DESC, chunk_id
		LIMIT $2
	)`, strings.Join(rankedParts, "\nUNION ALL\n")))
	embeddingJoin := `LEFT JOIN LATERAL (
		SELECT e.model, e.model_version
		FROM document_embeddings e
		WHERE e.chunk_id = f.chunk_id AND e.is_active
		ORDER BY e.created_at DESC, e.id DESC
		LIMIT 1
	) e ON true`
	if hasVector {
		embeddingJoin = fmt.Sprintf(`JOIN LATERAL (
			SELECT e.model, e.model_version
			FROM document_embeddings e
			WHERE e.chunk_id = f.chunk_id AND e.is_active AND e.model = $%d AND e.model_version = $%d
			ORDER BY e.created_at DESC, e.id DESC
			LIMIT 1
		) e ON true`, embeddingModelPlaceholder, embeddingModelVersionPlaceholder)
	}
	ctes = append(ctes, fmt.Sprintf(`selected AS (
		SELECT f.*, m.score, e.model AS embedding_model, e.model_version AS embedding_model_version
		FROM filtered f
		JOIN merged m ON m.chunk_id = f.chunk_id
		%s
	)`, embeddingJoin))
	querySQL := fmt.Sprintf(`WITH
	%s
		SELECT chunk_id, chunk_index, document_id, revision_id, source_id, title, section, page,
		       left(content, 2500), content_hash, canonical_url, revision, license, allow_external_processing, visibility,
		       document_type, language, applicable_brands, source_models, source_firmware_families, source_firmware_versions, revision_models, revision_firmware_families, revision_firmware_versions, chunk_models,
	       parser_version, embedding_model, embedding_model_version, knowledge_layer, score
	FROM selected
	ORDER BY score DESC, chunk_id
	LIMIT %d`, strings.Join(ctes, ",\n"), limit)
	var rows pgx.Rows
	var err error
	if hasVector {
		tx, txErr := s.Pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
		if txErr != nil {
			return nil, txErr
		}
		defer rollback(ctx, tx)
		if _, txErr = tx.Exec(ctx, `SET LOCAL hnsw.iterative_scan = relaxed_order`); txErr != nil {
			return nil, txErr
		}
		if _, txErr = tx.Exec(ctx, `SET LOCAL hnsw.ef_search = 64`); txErr != nil {
			return nil, txErr
		}
		rows, err = tx.Query(ctx, querySQL, args...)
	} else {
		rows, err = s.Pool.Query(ctx, querySQL, args...)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]knowledge.SearchHit, 0)
	for rows.Next() {
		var hit knowledge.SearchHit
		var visibility string
		var page *int
		var sourceBrands, sourceModels, sourceFirmwareFamilies, sourceFirmwareVersions, revisionModels, revisionFirmwareFamilies, revisionFirmwareVersions, chunkModels []byte
		var embeddingModel, embeddingModelVersion *string
		var layer string
		if err := rows.Scan(&hit.ChunkID, &hit.ChunkIndex, &hit.DocumentID, &hit.RevisionID, &hit.SourceID, &hit.Title, &hit.Section, &page, &hit.Excerpt, &hit.ContentHash, &hit.SourceURL, &hit.SourceRevision, &hit.License, &hit.AllowExternalProcessing, &visibility, &hit.DocumentType, &hit.Language, &sourceBrands, &sourceModels, &sourceFirmwareFamilies, &sourceFirmwareVersions, &revisionModels, &revisionFirmwareFamilies, &revisionFirmwareVersions, &chunkModels, &hit.ParserVersion, &embeddingModel, &embeddingModelVersion, &layer, &hit.Score); err != nil {
			return nil, err
		}
		if page != nil {
			hit.Page = *page
		}
		hit.Visibility = knowledge.Visibility(visibility)
		hit.KnowledgeLayer = knowledge.KnowledgeLayer(layer)
		if err := json.Unmarshal(sourceBrands, &hit.ApplicableBrands); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(sourceModels, &hit.ApplicableModels); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(sourceFirmwareFamilies, &hit.ApplicableFirmwareFamilies); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(sourceFirmwareVersions, &hit.ApplicableFirmwareVersions); err != nil {
			return nil, err
		}
		var revisionModelValues, chunkModelValues []string
		if err := json.Unmarshal(revisionModels, &revisionModelValues); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(chunkModels, &chunkModelValues); err != nil {
			return nil, err
		}
		hit.ChunkApplicableModels = chunkModelValues
		hit.ApplicableModels = mergeUniqueStrings(hit.ApplicableModels, revisionModelValues, chunkModelValues)
		var revisionFirmwareFamilyValues, revisionFirmwareVersionValues []string
		if err := json.Unmarshal(revisionFirmwareFamilies, &revisionFirmwareFamilyValues); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(revisionFirmwareVersions, &revisionFirmwareVersionValues); err != nil {
			return nil, err
		}
		hit.ApplicableFirmwareFamilies = mergeUniqueStrings(hit.ApplicableFirmwareFamilies, revisionFirmwareFamilyValues)
		hit.ApplicableFirmwareVersions = mergeUniqueStrings(hit.ApplicableFirmwareVersions, revisionFirmwareVersionValues)
		if embeddingModel != nil {
			hit.EmbeddingModel = *embeddingModel
		}
		if embeddingModelVersion != nil {
			hit.EmbeddingModelVersion = *embeddingModelVersion
		}
		result = append(result, hit)
	}
	return result, rows.Err()
}

func looksLikeSQLSearchText(text string) bool {
	value := strings.ToLower(strings.TrimSpace(text))
	if value == "" {
		return false
	}
	for _, marker := range []string{"'", ";", "--", "/*", "*/"} {
		if strings.Contains(value, marker) {
			return true
		}
	}
	return false
}

func mergeUniqueStrings(values ...[]string) []string {
	result := make([]string, 0)
	seen := make(map[string]struct{})
	for _, group := range values {
		for _, value := range group {
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			if _, ok := seen[value]; ok {
				continue
			}
			seen[value] = struct{}{}
			result = append(result, value)
		}
	}
	return result
}

func nullableUUID(value *uuid.UUID) any {
	if value == nil || *value == uuid.Nil {
		return nil
	}
	return *value
}

func nullableTime(value *time.Time) any {
	if value == nil || value.IsZero() {
		return nil
	}
	return value.UTC()
}

var _ application.KnowledgeStore = (*Store)(nil)

// Search and new diagnostic turns use the runtime pin. Historical lookups
// intentionally follow their original revision across cutovers.
func (s *Store) snapshotRevisionFilter(args *[]any) string {
	if s.snapshotDigest == "" {
		return "r.snapshot_payload_sha256 IS NULL"
	}
	*args = append(*args, s.snapshotDigest)
	return fmt.Sprintf("EXISTS (SELECT 1 FROM knowledge_snapshot_revisions sr WHERE sr.revision_id=r.id AND sr.snapshot_digest=$%d)", len(*args))
}
