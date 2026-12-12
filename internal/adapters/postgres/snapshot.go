package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
)

type KnowledgeSnapshot struct {
	Digest        string
	ReleaseDigest string
	ReleaseID     string
	ModelVersion  string
	SourceCount   int
}

func (s *Store) WithSnapshotStaging(payloadSHA256 string) *Store {
	clone := *s
	clone.snapshotPayload = payloadSHA256
	return &clone
}

func (s *Store) PinKnowledgeSnapshot(ctx context.Context, releaseDigest string) (*KnowledgeSnapshot, error) {
	var value KnowledgeSnapshot
	err := s.Pool.QueryRow(ctx, `
		SELECT digest, release_digest, release_id, model_version, source_count
		FROM knowledge_snapshots WHERE active
	`).Scan(&value.Digest, &value.ReleaseDigest, &value.ReleaseID, &value.ModelVersion, &value.SourceCount)
	if errors.Is(err, pgx.ErrNoRows) {
		s.snapshotDigest = ""
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if value.ReleaseDigest != releaseDigest {
		return nil, fmt.Errorf("%w: active knowledge snapshot requires its bound runtime release", domain.ErrConflict)
	}
	s.snapshotDigest = value.Digest
	return &value, nil
}

func (s *Store) StageKnowledgeSnapshot(ctx context.Context, value KnowledgeSnapshot, revisions []uuid.UUID) error {
	if len(revisions) == 0 || len(revisions) != value.SourceCount {
		return domain.ErrValidation
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	if _, err := tx.Exec(ctx, `
		INSERT INTO knowledge_snapshots (digest, release_digest, release_id, model_version, source_count)
		VALUES ($1,$2,$3,$4,$5) ON CONFLICT (digest) DO NOTHING
	`, value.Digest, value.ReleaseDigest, value.ReleaseID, value.ModelVersion, value.SourceCount); err != nil {
		return err
	}
	for _, revision := range revisions {
		if _, err := tx.Exec(ctx, `
			INSERT INTO knowledge_snapshot_revisions (snapshot_digest, revision_id)
			VALUES ($1,$2) ON CONFLICT DO NOTHING
		`, value.Digest, revision); err != nil {
			return err
		}
	}
	if err := validateSnapshotRevisions(ctx, tx, value); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func validateSnapshotRevisions(ctx context.Context, tx pgx.Tx, value KnowledgeSnapshot) error {
	var count int
	err := tx.QueryRow(ctx, `
		SELECT count(*) FROM knowledge_snapshot_revisions sr
		JOIN document_revisions r ON r.id = sr.revision_id
		JOIN knowledge_documents d ON d.id = r.document_id
		JOIN knowledge_sources src ON src.id = d.source_id
		WHERE sr.snapshot_digest = $1 AND src.review_status = 'approved' AND src.visibility = 'public'
		  AND r.snapshot_payload_sha256 IS NOT NULL AND r.status IN ('needs_review', 'active') AND r.parser_version = 'docling-v2'
		  AND EXISTS (SELECT 1 FROM document_chunks c WHERE c.revision_id = r.id)
		  AND NOT EXISTS (
		      SELECT 1 FROM document_chunks c
		      WHERE c.revision_id = r.id AND NOT EXISTS (
		          SELECT 1 FROM document_embeddings e
		          WHERE e.chunk_id = c.id AND e.is_active AND e.model = 'BAAI/bge-m3'
		            AND e.model_version = $2 AND e.dimensions = 1024 AND e.normalized))
	`, value.Digest, value.ModelVersion).Scan(&count)
	if err != nil {
		return err
	}
	if count != value.SourceCount {
		return fmt.Errorf("%w: snapshot has %d usable revisions, expected %d", domain.ErrConflict, count, value.SourceCount)
	}
	return nil
}

// DeactivateKnowledgeSnapshot restores legacy retrieval for new API processes
// only if the expected snapshot is still active. It keeps historical citations.
func (s *Store) DeactivateKnowledgeSnapshot(ctx context.Context, value KnowledgeSnapshot, actor identity.User) error {
	if actor.Role != identity.RoleAdmin {
		return domain.ErrForbidden
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	if err := lockSnapshotActivation(ctx, tx); err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `
		UPDATE knowledge_snapshots SET active=false WHERE active AND digest=$1 AND release_digest=$2
	`, value.Digest, value.ReleaseDigest)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return fmt.Errorf("%w: expected snapshot is no longer active", domain.ErrConflict)
	}
	if err := insertAudit(ctx, tx, snapshotAudit(value, actor, "deactivate")); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func lockSnapshotActivation(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(614721294028)")
	return err
}

func snapshotAudit(value KnowledgeSnapshot, actor identity.User, action string) audit.Entry {
	return audit.Entry{
		ID: uuid.New(), ActorID: actor.ID, ActorRole: actor.Role, ObjectType: "knowledge_snapshot",
		ObjectID: uuid.NewSHA1(uuid.NameSpaceURL, []byte(value.Digest)), Action: action,
		ParameterHash: value.Digest, DataVersion: "knowledge.snapshot.v1", CreatedAt: time.Now().UTC(),
	}
}

func (s *Store) ActivateKnowledgeSnapshot(ctx context.Context, value KnowledgeSnapshot, actor identity.User) error {
	if actor.Role != identity.RoleAdmin {
		return domain.ErrForbidden
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	if err := lockSnapshotActivation(ctx, tx); err != nil {
		return err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM knowledge_snapshots
		  WHERE digest=$1 AND release_digest=$2 AND release_id=$3 AND model_version=$4 AND source_count=$5)
	`, value.Digest, value.ReleaseDigest, value.ReleaseID, value.ModelVersion, value.SourceCount).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%w: snapshot must be staged before activation", domain.ErrConflict)
	}
	if _, err := tx.Exec(ctx, `
		SELECT r.id FROM document_revisions r
		JOIN knowledge_snapshot_revisions sr ON sr.revision_id=r.id
		WHERE sr.snapshot_digest=$1 ORDER BY r.id FOR UPDATE OF r
	`, value.Digest); err != nil {
		return err
	}
	if err := validateSnapshotRevisions(ctx, tx, value); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE document_revisions r SET status='active', updated_at=now()
		FROM knowledge_snapshot_revisions sr WHERE sr.snapshot_digest=$1
		  AND sr.revision_id=r.id AND r.status='needs_review'
	`, value.Digest); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE knowledge_snapshots SET active=false WHERE active AND digest<>$1", value.Digest); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE knowledge_snapshots SET active=true WHERE digest=$1", value.Digest); err != nil {
		return err
	}
	if err := insertAudit(ctx, tx, snapshotAudit(value, actor, "activate")); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
