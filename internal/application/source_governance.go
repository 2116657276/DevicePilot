package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

const sourceGovernanceAction = "knowledge_source_governance"

// SourceGovernanceUpdate is deliberately narrower than source registration:
// it can change only review and egress governance fields for an existing,
// hash-pinned source revision.
type SourceGovernanceUpdate struct {
	Actor                   identity.User
	SourceID                string
	Revision                string
	ContentSHA256           string
	AllowedUse              string
	AllowExternalProcessing bool
	ReviewStatus            knowledge.ReviewStatus
	ReviewerID              *uuid.UUID
	ReviewedAt              *time.Time
	Notes                   string
	IdempotencyKey          string
	RequestHash             string
	Now                     time.Time
	Audit                   audit.Entry
}

type SourceGovernanceStore interface {
	UpdateKnowledgeSourceGovernance(context.Context, SourceGovernanceUpdate) error
}

type SourceGovernanceService struct {
	store SourceGovernanceStore
	clock Clock
	ids   IDGenerator
}

func NewSourceGovernanceService(store SourceGovernanceStore, clock Clock, ids IDGenerator) (*SourceGovernanceService, error) {
	if store == nil || clock == nil || ids == nil {
		return nil, domain.ErrValidation
	}
	return &SourceGovernanceService{store: store, clock: clock, ids: ids}, nil
}

func (s *SourceGovernanceService) Update(ctx context.Context, actor identity.User, manifest SourceManifest, idempotencyKey string) error {
	if actor.Role != identity.RoleAdmin {
		return domain.ErrForbidden
	}
	if strings.TrimSpace(idempotencyKey) == "" || len(strings.TrimSpace(idempotencyKey)) < 16 || len(idempotencyKey) > 128 {
		return domain.ErrValidation
	}
	if strings.TrimSpace(manifest.SourceID) == "" || strings.TrimSpace(manifest.Revision) == "" || !validSHA256(manifest.ContentSHA256) || strings.TrimSpace(manifest.AllowedUse) == "" {
		return domain.ErrValidation
	}
	if manifest.ReviewStatus != knowledge.ReviewPending && manifest.ReviewStatus != knowledge.ReviewApproved && manifest.ReviewStatus != knowledge.ReviewRejected {
		return domain.ErrValidation
	}
	if manifest.AllowExternalProcessing && manifest.ReviewStatus != knowledge.ReviewApproved {
		return domain.ErrForbidden
	}
	if manifest.AllowExternalProcessing && strings.Contains(strings.ToLower(manifest.Notes), LocalAIReviewerID) {
		// The local AI reviewer may classify and quarantine sources, but it can
		// never sign an external-processing licence change. A real administrator
		// must submit a separate fixed source/revision/hash governance update.
		return domain.ErrForbidden
	}
	if manifest.ReviewStatus == knowledge.ReviewApproved || manifest.ReviewStatus == knowledge.ReviewRejected {
		if manifest.ReviewerID == nil || *manifest.ReviewerID == uuid.Nil || manifest.ReviewedAt == nil || manifest.ReviewedAt.IsZero() {
			return domain.ErrValidation
		}
	}
	now := s.clock.Now().UTC()
	requestHash := governanceHash(manifest, idempotencyKey)
	entry := audit.Entry{ID: s.ids.New(), ActorID: actor.ID, ActorRole: actor.Role, ObjectType: "knowledge_source", Action: "governance_sync", ParameterHash: requestHash, DataVersion: "knowledge.source-governance.v1", CreatedAt: now}
	return s.store.UpdateKnowledgeSourceGovernance(ctx, SourceGovernanceUpdate{
		Actor: actor, SourceID: strings.TrimSpace(manifest.SourceID), Revision: strings.TrimSpace(manifest.Revision), ContentSHA256: strings.ToLower(strings.TrimSpace(manifest.ContentSHA256)),
		AllowedUse: strings.TrimSpace(manifest.AllowedUse), AllowExternalProcessing: manifest.AllowExternalProcessing, ReviewStatus: manifest.ReviewStatus,
		ReviewerID: manifest.ReviewerID, ReviewedAt: manifest.ReviewedAt, Notes: strings.TrimSpace(manifest.Notes), IdempotencyKey: strings.TrimSpace(idempotencyKey), RequestHash: requestHash, Now: now, Audit: entry,
	})
}

func governanceHash(manifest SourceManifest, idempotencyKey string) string {
	payload, _ := json.Marshal(struct {
		SourceID       string                 `json:"source_id"`
		Revision       string                 `json:"revision"`
		Hash           string                 `json:"content_sha256"`
		AllowedUse     string                 `json:"allowed_use"`
		External       bool                   `json:"allow_external_processing"`
		ReviewStatus   knowledge.ReviewStatus `json:"review_status"`
		ReviewerID     *uuid.UUID             `json:"reviewer_id,omitempty"`
		ReviewedAt     *time.Time             `json:"reviewed_at,omitempty"`
		Notes          string                 `json:"notes"`
		IdempotencyKey string                 `json:"idempotency_key"`
	}{manifest.SourceID, manifest.Revision, strings.ToLower(strings.TrimSpace(manifest.ContentSHA256)), manifest.AllowedUse, manifest.AllowExternalProcessing, manifest.ReviewStatus, manifest.ReviewerID, manifest.ReviewedAt, manifest.Notes, idempotencyKey})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func validSHA256(value string) bool {
	if len(strings.TrimSpace(value)) != 64 {
		return false
	}
	_, err := hex.DecodeString(strings.TrimSpace(value))
	return err == nil
}
