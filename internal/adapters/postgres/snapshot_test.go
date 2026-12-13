package postgres

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/platform"
)

func TestPostgresKnowledgeSnapshotPinsAndRollsBack(t *testing.T) {
	databaseURL := os.Getenv("TEST_KNOWLEDGE_SNAPSHOT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_KNOWLEDGE_SNAPSHOT_DATABASE_URL requires a dedicated empty migrated database")
	}
	ctx := context.Background()
	store, err := New(ctx, databaseURL, 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	var alreadyUsed bool
	if err := store.Pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM knowledge_snapshots)").Scan(&alreadyUsed); err != nil || alreadyUsed {
		t.Fatalf("snapshot test requires an empty dedicated database: exists=%t err=%v", alreadyUsed, err)
	}
	now := time.Now().UTC()
	admin := identity.User{ID: uuid.New(), Role: identity.RoleAdmin}
	reader := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO users VALUES ($1, $2, 'test-only', 'Snapshot tester', 'admin', $3)`, admin.ID, admin.ID.String()+"@example.test", now); err != nil {
		t.Fatal(err)
	}
	objects := memory.NewObjectStore()

	meta := func(marker string) KnowledgeSnapshot {
		return KnowledgeSnapshot{Digest: hashBytes([]byte(marker)), ReleaseID: marker,
			ReleaseDigest: hashBytes([]byte("release-" + marker)), ModelVersion: "test-bge", SourceCount: 1}
	}
	first, second := meta("first"), meta("second")
	pin := func(value KnowledgeSnapshot) *Store {
		t.Helper()
		pinned := *store
		got, err := pinned.PinKnowledgeSnapshot(ctx, value.ReleaseDigest)
		if err != nil || got == nil || got.Digest != value.Digest {
			t.Fatalf("pin %s: %+v, %v", value.ReleaseID, got, err)
		}
		return &pinned
	}
	assertSearch := func(pinned *Store, id uuid.UUID) {
		t.Helper()
		hits, err := pinned.SearchKnowledge(ctx, reader, knowledge.SearchQuery{Text: "snapshotprobe"})
		if err != nil {
			t.Fatal(err)
		}
		if id == uuid.Nil && len(hits) == 0 {
			return
		}
		if len(hits) != 1 || hits[0].RevisionID != id {
			t.Fatalf("search for %v returned %#v", id, hits)
		}
	}

	var firstChunk uuid.UUID
	stage := func(value KnowledgeSnapshot) (uuid.UUID, application.KnowledgeCitation) {
		t.Helper()
		content := "snapshotprobe " + value.ReleaseID
		revisionID := uuid.New()
		staging := store.WithSnapshotStaging(hashBytes([]byte(content)))
		svc, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: staging, Objects: objects, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}})
		if err != nil {
			t.Fatal(err)
		}
		command := application.RegisterKnowledgeSourceCommand{Actor: admin, SourceID: "fixture-snapshotprobe",
			Title: "Snapshot probe", Publisher: "Test", CanonicalURL: "https://example.test/snapshot",
			RetrievedAt: now, Revision: value.ReleaseID, License: "CC0-1.0", AllowedUse: "local test",
			DeclaredSHA256: hashBytes([]byte(content)), ApplicableModels: []string{"Fixture"},
			DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic,
			ReviewStatus: knowledge.ReviewApproved, ReviewerID: &admin.ID, ReviewedAt: &now,
			ContentType: "text/plain", Content: []byte(content)}
		registered, err := svc.RegisterSnapshotSource(ctx, command, revisionID)
		if err != nil || !registered.Created || registered.Task.ID != 0 {
			t.Fatalf("register: %+v, %v", registered, err)
		}
		if _, err := store.GetKnowledgeObject(ctx, reader, revisionID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("incomplete staged original is visible: %v", err)
		}
		if err := svc.StartRevision(ctx, admin, revisionID); err != nil {
			t.Fatal(err)
		}
		resumed, err := svc.RegisterSnapshotSource(ctx, command, revisionID)
		if err != nil || resumed.Created || resumed.Revision.Status != knowledge.RevisionProcessing {
			t.Fatalf("resume interrupted staging: %+v, %v", resumed, err)
		}
		if err := store.ActivateKnowledgeSnapshot(ctx, value, admin); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("activation before staging: %v", err)
		}
		chunk := knowledge.Chunk{ID: uuid.New(), RevisionID: revisionID, Title: "Snapshot", Section: "Section",
			Content: content, ContentHash: hashBytes([]byte(content)), Language: "en", ParserVersion: knowledge.DefaultDoclingParserVersion}
		vector := make([]float32, 1024)
		vector[0] = 1
		parsed := knowledge.ParsedDocument{RevisionID: revisionID, ContentSHA256: command.DeclaredSHA256,
			ParserVersion: chunk.ParserVersion, Quality: knowledge.QualityReport{ModelMatched: true, LicenseRegistered: true},
			Chunks: []knowledge.Chunk{chunk}, Embeddings: []knowledge.Embedding{{ChunkID: chunk.ID, Model: "BAAI/bge-m3",
				ModelVersion: value.ModelVersion, Dimensions: 1024, Vector: vector, BatchID: "snapshot-test", Normalized: true, CreatedAt: now}}}
		if firstChunk == uuid.Nil {
			firstChunk = chunk.ID
		} else {
			// Fail after a full batch, reusing a chunk ID from the pinned snapshot.
			// The first 64 writes must disappear and the original must survive.
			for i := 1; i <= 64; i++ {
				next, emb := chunk, parsed.Embeddings[0]
				next.ID = uuid.New()
				next.ChunkIndex = i
				next.Title = "Additional"
				next.Content = "other material"
				next.ContentHash = hashBytes([]byte(next.Content))
				emb.ChunkID = next.ID
				parsed.Chunks = append(parsed.Chunks, next)
				parsed.Embeddings = append(parsed.Embeddings, emb)
			}
			last := parsed.Chunks[64].ID
			parsed.Chunks[64].ID, parsed.Embeddings[64].ChunkID = firstChunk, firstChunk
			if err := svc.CommitStagedSnapshotRevision(ctx, admin, revisionID, parsed); !errors.Is(err, domain.ErrConflict) {
				t.Fatalf("late chunk conflict: %v", err)
			}
			var count int
			if err := store.Pool.QueryRow(ctx, "SELECT count(*) FROM document_chunks WHERE revision_id=$1", revisionID).Scan(&count); err != nil || count != 0 {
				t.Fatalf("partial chunk writes: count=%d err=%v", count, err)
			}
			parsed.Chunks[64].ID, parsed.Embeddings[64].ChunkID = last, last
		}
		if err := svc.CommitStagedSnapshotRevision(ctx, admin, revisionID, parsed); err != nil {
			t.Fatal(err)
		}
		if err := svc.CommitStagedSnapshotRevision(ctx, admin, revisionID, parsed); err != nil {
			t.Fatalf("commit replay: %v", err)
		}
		var vectors int
		if err := store.Pool.QueryRow(ctx, "SELECT count(*) FROM document_embeddings e JOIN document_chunks c ON c.id=e.chunk_id WHERE c.revision_id=$1", revisionID).Scan(&vectors); err != nil || vectors != len(parsed.Embeddings) {
			t.Fatalf("replayed vectors: count=%d err=%v", vectors, err)
		}
		if err := store.StageKnowledgeSnapshot(ctx, value, []uuid.UUID{revisionID}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.GetKnowledgeObject(ctx, reader, revisionID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("staged original is visible: %v", err)
		}
		return revisionID, application.KnowledgeCitation{DocumentID: registered.Document.ID, RevisionID: revisionID,
			Section: chunk.Section, Excerpt: content, SourceURL: command.CanonicalURL}
	}

	firstID, oldCitation := stage(first)
	assertSearch(store, uuid.Nil)
	if err := store.ActivateKnowledgeSnapshot(ctx, first, admin); err != nil {
		t.Fatal(err)
	}
	oldRuntime := pin(first)
	assertSearch(oldRuntime, firstID)
	secondID, secondCitation := stage(second)
	assertSearch(oldRuntime, firstID)
	if err := store.ActivateKnowledgeSnapshot(ctx, second, admin); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PinKnowledgeSnapshot(ctx, strings.Repeat("0", 64)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("mismatched release pinned: %v", err)
	}
	newRuntime := pin(second)
	assertSearch(newRuntime, secondID)
	assertSearch(oldRuntime, firstID)
	if err := newRuntime.ValidateKnowledgeCitation(ctx, reader, oldCitation); err != nil {
		t.Fatalf("historical citation after cutover: %v", err)
	}
	if err := store.ActivateKnowledgeSnapshot(ctx, first, admin); err != nil {
		t.Fatal(err)
	}
	rolledBack := pin(first)
	assertSearch(rolledBack, firstID)
	if err := rolledBack.ValidateKnowledgeCitation(ctx, reader, secondCitation); err != nil {
		t.Fatalf("historical B citation after rollback: %v", err)
	}
	deviceID := uuid.New()
	if _, err := store.Pool.Exec(ctx, `INSERT INTO devices (id, owner_id, brand, model, serial_number, notes, created_at)
		VALUES ($1, $2, 'Test', 'Fixture', 'snapshot-test', '', $3)`, deviceID, admin.ID, now); err != nil {
		t.Fatal(err)
	}
	check := func(runtime *Store, c application.KnowledgeCitation, want error) {
		t.Helper()
		err := runtime.ValidateCitations(ctx, reader, deviceID, []diagnosis.Citation{{
			DocumentID: c.DocumentID, RevisionID: c.RevisionID,
			Section: c.Section, Excerpt: c.Excerpt, SourceURL: c.SourceURL,
		}})
		if !errors.Is(err, want) {
			t.Fatalf("pin %q, citation %v: got %v, want %v", runtime.snapshotDigest, c.RevisionID, err, want)
		}
	}
	check(newRuntime, secondCitation, nil)
	check(rolledBack, oldCitation, nil)
	check(rolledBack, secondCitation, domain.ErrNotFound)
	assertSearch(newRuntime, secondID)
	if err := store.DeactivateKnowledgeSnapshot(ctx, first, admin); err != nil {
		t.Fatal(err)
	}
	assertSearch(store, uuid.Nil)
	check(store, secondCitation, domain.ErrNotFound)
	revoker, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: store, Objects: objects, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := revoker.RevokeRevision(ctx, admin, firstID); err != nil {
		t.Fatal(err)
	}
	assertSearch(oldRuntime, uuid.Nil)
	if err := newRuntime.ValidateKnowledgeCitation(ctx, reader, oldCitation); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("revoked historical citation: %v", err)
	}
	if _, err := store.GetKnowledgeObject(ctx, reader, firstID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("revoked original: %v", err)
	}
}
