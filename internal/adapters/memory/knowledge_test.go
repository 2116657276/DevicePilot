package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
)

func TestMemoryExternalEgressAllowsOnlyResolvedPublicModelScope(t *testing.T) {
	ctx := context.Background()
	store := NewStore()
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store: store, Objects: NewObjectStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	actor := identity.User{ID: uuid.New(), Email: "egress-memory@example.test", Role: identity.RoleAdmin, CreatedAt: now}
	modelID := uuid.MustParse("00000000-0000-0000-0000-000000000101")
	query := knowledge.SearchQuery{
		Text: "temperature evidence", Brand: "Creality", Model: "Ender-3 V2", ProductModelID: modelID,
		ExternalEgressOnly: true, Limit: 20,
	}

	// The exception is deliberately exercised at each supported scope layer.
	sourceScoped := registerMemoryEgressFixture(t, store, service, actor, memoryEgressFixture{
		SourceID: "source-scoped", SourceModels: []string{"Ender-3 V2"},
	})
	_ = registerMemoryEgressFixture(t, store, service, actor, memoryEgressFixture{
		SourceID: "revision-scoped", RevisionModels: []string{"Ender-3 V2"},
	})
	_ = registerMemoryEgressFixture(t, store, service, actor, memoryEgressFixture{
		SourceID: "chunk-scoped", ChunkModels: []string{"Ender-3 V2"},
	})
	flagged := registerMemoryEgressFixture(t, store, service, actor, memoryEgressFixture{
		SourceID: "legacy-flag", AllowExternalProcessing: true,
	})
	_ = registerMemoryEgressFixture(t, store, service, actor, memoryEgressFixture{
		SourceID: "unbound-public",
	})
	_ = registerMemoryEgressFixture(t, store, service, actor, memoryEgressFixture{
		SourceID: "mismatched-public", SourceModels: []string{"CR-10"},
	})
	_ = registerMemoryEgressFixture(t, store, service, actor, memoryEgressFixture{
		SourceID: "wildcard-public", SourceModels: []string{"*"},
	})
	_ = registerMemoryEgressFixture(t, store, service, actor, memoryEgressFixture{
		SourceID: "pending-public", SourceModels: []string{"Ender-3 V2"}, ReviewStatus: knowledge.ReviewPending,
	})
	_ = registerMemoryEgressFixture(t, store, service, actor, memoryEgressFixture{
		SourceID: "internal-scoped", SourceModels: []string{"Ender-3 V2"}, Visibility: knowledge.VisibilityInternal,
	})
	_ = registerMemoryEgressFixture(t, store, service, actor, memoryEgressFixture{
		SourceID: "private-scoped", SourceModels: []string{"Ender-3 V2"}, Visibility: knowledge.VisibilityPrivate, OwnerID: &actor.ID,
	})

	hits, err := store.SearchKnowledge(ctx, actor, query)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool, len(hits))
	for _, hit := range hits {
		seen[hit.SourceID] = true
	}
	for _, sourceID := range []string{"source-scoped", "revision-scoped", "chunk-scoped", "legacy-flag"} {
		if !seen[sourceID] {
			t.Errorf("approved public egress source %q was filtered: hits=%#v", sourceID, hits)
		}
	}
	for _, sourceID := range []string{"unbound-public", "mismatched-public", "wildcard-public", "pending-public", "internal-scoped", "private-scoped"} {
		if seen[sourceID] {
			t.Errorf("unsafe egress source %q was returned: hits=%#v", sourceID, hits)
		}
	}
	if len(hits) != 4 {
		t.Fatalf("external egress hits = %#v, want exactly four governed sources", hits)
	}
	withoutCatalog := query
	withoutCatalog.ProductModelID = uuid.Nil
	flagOnlyHits, err := store.SearchKnowledge(ctx, actor, withoutCatalog)
	if err != nil {
		t.Fatal(err)
	}
	if len(flagOnlyHits) != 1 || flagOnlyHits[0].SourceID != "legacy-flag" {
		t.Fatalf("unresolved catalog query widened external egress: %#v", flagOnlyHits)
	}
	if flagged.Source.SourceID == "" || sourceScoped.Source.SourceID == "" {
		t.Fatal("fixture registration did not return source metadata")
	}

	unknown := query
	unknown.ProductModelID = uuid.New()
	unknownHits, err := store.SearchKnowledge(ctx, actor, unknown)
	if err != nil {
		t.Fatal(err)
	}
	if len(unknownHits) != 0 {
		t.Fatalf("unknown catalog model enabled external egress: %#v", unknownHits)
	}
}

type memoryEgressFixture struct {
	SourceID                string
	SourceModels            []string
	RevisionModels          []string
	ChunkModels             []string
	AllowExternalProcessing bool
	Visibility              knowledge.Visibility
	ReviewStatus            knowledge.ReviewStatus
	OwnerID                 *uuid.UUID
}

func registerMemoryEgressFixture(t *testing.T, store *Store, service *application.KnowledgeService, actor identity.User, fixture memoryEgressFixture) application.RegisteredKnowledge {
	t.Helper()
	if fixture.Visibility == "" {
		fixture.Visibility = knowledge.VisibilityPublic
	}
	if fixture.ReviewStatus == "" {
		fixture.ReviewStatus = knowledge.ReviewApproved
	}
	content := []byte(fixture.SourceID + " temperature evidence")
	contentHash := sha256.Sum256(content)
	contentSHA256 := hex.EncodeToString(contentHash[:])
	reviewedAt := time.Now().UTC()
	command := application.RegisterKnowledgeSourceCommand{
		Actor: actor, SourceID: fixture.SourceID, Title: fixture.SourceID, Publisher: "memory fixture",
		CanonicalURL: "https://example.test/" + fixture.SourceID, RetrievedAt: reviewedAt, Revision: "v1",
		License: "fixture", AllowedUse: "controlled egress test", DeclaredSHA256: contentSHA256,
		ApplicableBrands: []string{"Creality"}, ApplicableModels: append([]string(nil), fixture.SourceModels...),
		DocumentType: "manual", Language: "en", AllowExternalProcessing: fixture.AllowExternalProcessing,
		Visibility: fixture.Visibility, OwnerID: fixture.OwnerID, ReviewStatus: fixture.ReviewStatus,
		ContentType: "text/plain", Content: content,
	}
	if fixture.ReviewStatus == knowledge.ReviewApproved {
		command.ReviewerID = &actor.ID
		command.ReviewedAt = &reviewedAt
	}
	registered, err := service.RegisterSource(context.Background(), command)
	if err != nil {
		t.Fatalf("register %s: %v", fixture.SourceID, err)
	}
	if err := service.StartRevision(context.Background(), actor, registered.Revision.ID); err != nil {
		t.Fatalf("start %s: %v", fixture.SourceID, err)
	}
	chunkText := "temperature evidence for " + fixture.SourceID
	chunk := knowledge.Chunk{
		ID: uuid.New(), RevisionID: registered.Revision.ID, ChunkIndex: 0, Title: "Temperature",
		Section: "Safety", Content: chunkText, ContentHash: hashString(chunkText), Language: "en",
		ParserVersion: "memory-test", ApplicableModels: append([]string(nil), fixture.ChunkModels...),
	}
	parsed := knowledge.ParsedDocument{
		RevisionID: registered.Revision.ID, ContentSHA256: registered.Revision.ContentSHA256,
		ParserVersion: "memory-test", Quality: knowledge.QualityReport{Pages: 1, ModelMatched: true, LicenseRegistered: true},
		Chunks: []knowledge.Chunk{chunk}, Embeddings: []knowledge.Embedding{{
			ChunkID: chunk.ID, Model: "BAAI/bge-m3", ModelVersion: "memory-test", Dimensions: 1024,
			Vector: make([]float32, 1024), BatchID: "memory-" + fixture.SourceID, Normalized: true, CreatedAt: reviewedAt,
		}},
	}
	if err := service.CommitParsedRevision(context.Background(), actor, registered.Revision.ID, parsed); err != nil {
		t.Fatalf("commit %s: %v", fixture.SourceID, err)
	}
	if len(fixture.RevisionModels) > 0 {
		store.mu.Lock()
		revision := store.knowledgeRevisions[registered.Revision.ID]
		revision.ApplicableModels = append([]string(nil), fixture.RevisionModels...)
		store.knowledgeRevisions[registered.Revision.ID] = revision
		store.mu.Unlock()
	}
	return registered
}

func hashString(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
