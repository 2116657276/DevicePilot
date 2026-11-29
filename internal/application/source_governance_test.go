package application_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	. "github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

func TestSourceGovernanceRequiresAdminAndIsHashPinnedAndIdempotent(t *testing.T) {
	clock := fixedClock{now: time.Date(2026, 8, 8, 8, 0, 0, 0, time.UTC)}
	ids := &incrementingIDs{}
	store := memory.NewStore()
	knowledgeService, err := NewKnowledgeService(KnowledgeServiceOptions{
		Store:   store,
		Objects: memory.NewObjectStore(),
		Clock:   clock,
		IDs:     ids,
	})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.User{ID: uuid.New(), Role: identity.RoleAdmin}
	content := []byte("approved external evaluation excerpt")
	hash := sha256.Sum256(content)
	reviewedAt := clock.now
	registered, err := knowledgeService.RegisterSource(context.Background(), RegisterKnowledgeSourceCommand{
		Actor: admin, SourceID: "governance-fixture", Title: "Governance fixture", Publisher: "Fixture",
		CanonicalURL: "https://example.test/governance", RetrievedAt: clock.now, Revision: "fixed-1",
		License: "GPL-3.0-only", AllowedUse: "local indexing", DeclaredSHA256: hex.EncodeToString(hash[:]),
		DocumentType: "manual", Language: "en", ContentType: "text/plain", Content: content,
		Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewPending,
	})
	if err != nil {
		t.Fatal(err)
	}
	governance, err := NewSourceGovernanceService(store, clock, ids)
	if err != nil {
		t.Fatal(err)
	}

	approved := SourceManifest{
		SourceID: "governance-fixture", Revision: "fixed-1", ContentSHA256: hex.EncodeToString(hash[:]),
		AllowedUse:              "local indexing and controlled de-identified quality evaluation",
		AllowExternalProcessing: true, ReviewStatus: knowledge.ReviewApproved,
		ReviewerID: &admin.ID, ReviewedAt: &reviewedAt, Notes: "fixed license evidence",
	}
	if err := governance.Update(context.Background(), identity.User{ID: uuid.New(), Role: identity.RoleCustomer}, approved, "governance-key-001"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("customer governance update error = %v", err)
	}
	pendingExternal := approved
	pendingExternal.ReviewStatus = knowledge.ReviewPending
	if err := governance.Update(context.Background(), admin, pendingExternal, "governance-key-002"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("pending external governance update error = %v", err)
	}
	aiExternal := approved
	aiExternal.Notes = "reviewer=" + LocalAIReviewerID + "; fixed license evidence"
	if err := governance.Update(context.Background(), admin, aiExternal, "governance-key-ai"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("AI reviewer must not grant external processing: %v", err)
	}

	if err := governance.Update(context.Background(), admin, approved, "governance-key-003"); err != nil {
		t.Fatal(err)
	}
	if err := governance.Update(context.Background(), admin, approved, "governance-key-003"); err != nil {
		t.Fatalf("same governance request was not replayable: %v", err)
	}
	changed := approved
	changed.AllowedUse = "changed after approval"
	if err := governance.Update(context.Background(), admin, changed, "governance-key-003"); !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatalf("changed replay error = %v", err)
	}
	wrongHash := approved
	wrongHash.ContentSHA256 = "b" + approved.ContentSHA256[1:]
	if err := governance.Update(context.Background(), admin, wrongHash, "governance-key-004"); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("wrong hash error = %v", err)
	}

	updated, err := knowledgeService.GetSource(context.Background(), admin, registered.Source.SourceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(updated) != 1 || !updated[0].Source.AllowExternalProcessing || updated[0].Source.ReviewStatus != knowledge.ReviewApproved {
		t.Fatalf("governance fields were not updated: %#v", updated)
	}
	var auditCount int
	for _, entry := range store.AuditEntries() {
		if entry.Action == "governance_sync" {
			auditCount++
		}
	}
	if auditCount != 1 {
		t.Fatalf("governance audit count = %d", auditCount)
	}
}
