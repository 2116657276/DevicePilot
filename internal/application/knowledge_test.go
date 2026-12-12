package application_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	. "github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

func TestKnowledgeRegistrationProcessingCommitReplayAndCitationACL(t *testing.T) {
	clock := fixedClock{now: time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)}
	ids := &incrementingIDs{}
	store := memory.NewStore()
	objects := memory.NewObjectStore()
	service, err := NewKnowledgeService(KnowledgeServiceOptions{Store: store, Objects: objects, Clock: clock, IDs: ids})
	if err != nil {
		t.Fatal(err)
	}
	operator := identity.User{ID: uuid.New(), Role: identity.RoleAdmin}
	reviewedAt := clock.now
	content := []byte("registered safety material")
	command := RegisterKnowledgeSourceCommand{Actor: operator, SourceID: "fixture-source", Title: "Fixture source", Publisher: "Fixture publisher", CanonicalURL: "https://example.test/fixture", RetrievedAt: clock.now, Revision: "2026-08", License: "CC BY", AllowedUse: "index and cite", DeclaredSHA256: hashBytes(content), ApplicableBrands: []string{"Marlin"}, ApplicableModels: []string{"Reference-1"}, DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ReviewerID: &operator.ID, ReviewedAt: &reviewedAt, ContentType: "text/plain", Content: content}
	registered, err := service.RegisterSource(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	if !registered.Created || registered.Task.ID == 0 {
		t.Fatalf("initial registration outcome = %#v", registered)
	}
	replayed, err := service.RegisterSource(context.Background(), command)
	if err != nil {
		t.Fatalf("same source registration was not replayable: %v", err)
	}
	if replayed.Created || replayed.Revision.ID != registered.Revision.ID || replayed.Task.ID != registered.Task.ID {
		t.Fatalf("replayed registration outcome = %#v", replayed)
	}
	if registered.Object.Key != registered.Revision.ObjectKey || !strings.Contains(registered.Revision.ObjectKey, registered.Revision.ID.String()) {
		t.Fatalf("object key mismatch: %#v %#v", registered.Object, registered.Revision)
	}
	if err := service.StartRevision(context.Background(), operator, registered.Revision.ID); err != nil {
		t.Fatal(err)
	}
	chunkContent := "Temperature error: stop and inspect the device"
	chunk := knowledge.Chunk{ID: uuid.New(), RevisionID: registered.Revision.ID, ChunkIndex: 0, Title: "Temperature", Section: "MINTEMP", Content: chunkContent, ContentHash: hashBytes([]byte(chunkContent)), Language: "en", ParserVersion: "docling-test-1"}
	parsed := knowledge.ParsedDocument{RevisionID: registered.Revision.ID, ContentSHA256: registered.Revision.ContentSHA256, ParserVersion: "docling-test-1", Quality: knowledge.QualityReport{Pages: 1, ModelMatched: true, LicenseRegistered: true}, Chunks: []knowledge.Chunk{chunk}, Embeddings: []knowledge.Embedding{{ChunkID: chunk.ID, Model: "BAAI/bge-m3", ModelVersion: "2026-01", Dimensions: 1024, Vector: make([]float32, 1024), BatchID: "batch-1", Normalized: true, CreatedAt: clock.now}}}
	if err := service.CommitParsedRevision(context.Background(), operator, registered.Revision.ID, parsed); err != nil {
		t.Fatal(err)
	}
	if err := service.CommitParsedRevision(context.Background(), operator, registered.Revision.ID, parsed); err != nil {
		t.Fatalf("same commit was not replayable: %v", err)
	}
	hits, err := service.Search(context.Background(), operator, knowledge.SearchQuery{Text: "temperature error", Brand: "Marlin", Model: "Reference-1", Revision: "2026-08", Limit: 5})
	if err != nil || len(hits) != 1 || hits[0].RevisionID != registered.Revision.ID {
		t.Fatalf("search hits = %#v, %v", hits, err)
	}
	if err := service.ValidateCitation(context.Background(), operator, KnowledgeCitation{DocumentID: registered.Document.ID, RevisionID: registered.Revision.ID, Section: "MINTEMP", Excerpt: "stop and inspect", SourceURL: registered.Source.CanonicalURL}); err != nil {
		t.Fatalf("valid citation rejected: %v", err)
	}
	if err := service.ValidateCitation(context.Background(), identity.User{ID: uuid.New(), Role: identity.RoleCustomer}, KnowledgeCitation{DocumentID: registered.Document.ID, RevisionID: registered.Revision.ID, Section: "MINTEMP", Excerpt: "stop and inspect", SourceURL: registered.Source.CanonicalURL}); err != nil {
		// Public approved source is intentionally accessible to the customer.
		t.Fatalf("public citation rejected for customer: %v", err)
	}
	if err := service.RevokeRevision(context.Background(), operator, registered.Revision.ID); err != nil {
		t.Fatal(err)
	}
	if hits, err := service.Search(context.Background(), operator, knowledge.SearchQuery{Text: "temperature error", Model: "Reference-1", Limit: 5}); err != nil || len(hits) != 0 {
		t.Fatalf("revoked source search = %#v, %v", hits, err)
	}

	privateOwner := uuid.New()
	private, err := service.RegisterSource(context.Background(), RegisterKnowledgeSourceCommand{Actor: operator, SourceID: "private-fixture", Title: "Private source", Publisher: "Fixture publisher", CanonicalURL: "https://example.test/private", RetrievedAt: clock.now, Revision: "v1", License: "internal", AllowedUse: "private support", DeclaredSHA256: hashBytes([]byte("private")), DocumentType: "case", Language: "en", Visibility: knowledge.VisibilityPrivate, OwnerID: &privateOwner, ReviewStatus: knowledge.ReviewApproved, ReviewerID: &operator.ID, ReviewedAt: &reviewedAt, ContentType: "text/plain", Content: []byte("private")})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.StartRevision(context.Background(), operator, private.Revision.ID); err != nil {
		t.Fatal(err)
	}
	privateChunkText := "private repair case"
	privateChunk := knowledge.Chunk{ID: uuid.New(), RevisionID: private.Revision.ID, ChunkIndex: 0, Title: "Case", Section: "Repair", Content: privateChunkText, ContentHash: hashBytes([]byte(privateChunkText)), Language: "en", ParserVersion: "docling-test-1"}
	privateParsed := parsed
	privateParsed.RevisionID = private.Revision.ID
	privateParsed.ContentSHA256 = private.Revision.ContentSHA256
	privateParsed.Chunks = []knowledge.Chunk{privateChunk}
	privateParsed.Embeddings = []knowledge.Embedding{{ChunkID: privateChunk.ID, Model: "BAAI/bge-m3", ModelVersion: "2026-01", Dimensions: 1024, Vector: make([]float32, 1024), BatchID: "batch-private", CreatedAt: clock.now}}
	if err := service.CommitParsedRevision(context.Background(), operator, private.Revision.ID, privateParsed); err != nil {
		t.Fatal(err)
	}
	if hits, err := service.Search(context.Background(), identity.User{ID: privateOwner, Role: identity.RoleCustomer}, knowledge.SearchQuery{Text: "private repair", Limit: 5}); err != nil || len(hits) != 1 {
		t.Fatalf("private owner search = %#v, %v", hits, err)
	}
	if hits, err := service.Search(context.Background(), identity.User{ID: uuid.New(), Role: identity.RoleCustomer}, knowledge.SearchQuery{Text: "private repair", Limit: 5}); err != nil || len(hits) != 0 {
		t.Fatalf("private non-owner search = %#v, %v", hits, err)
	}
	if signed, err := service.PresignOriginal(context.Background(), identity.User{ID: privateOwner, Role: identity.RoleCustomer}, private.Revision.ID, 10*time.Minute); err != nil || !strings.HasPrefix(signed, "memory://") {
		t.Fatalf("private owner presign = %q, %v", signed, err)
	}
	if _, err := service.PresignOriginal(context.Background(), identity.User{ID: uuid.New(), Role: identity.RoleCustomer}, private.Revision.ID, 10*time.Minute); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("private non-owner presign error = %v", err)
	}

	badContent := []byte("different")
	_, err = service.RegisterSource(context.Background(), RegisterKnowledgeSourceCommand{Actor: operator, SourceID: "bad-hash", Title: "Bad", Publisher: "Fixture", CanonicalURL: "https://example.test/bad", RetrievedAt: clock.now, Revision: "v1", License: "CC BY", AllowedUse: "index", DeclaredSHA256: hashBytes(content), DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ReviewerID: &operator.ID, ReviewedAt: &reviewedAt, ContentType: "text/plain", Content: badContent})
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("declared hash mismatch error = %v", err)
	}
}

func TestKnowledgeSearchIsolatesCrealityEnderSliceFromPrusa(t *testing.T) {
	clock := fixedClock{now: time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)}
	store := memory.NewStore()
	service, err := NewKnowledgeService(KnowledgeServiceOptions{Store: store, Objects: memory.NewObjectStore(), Clock: clock, IDs: &incrementingIDs{}})
	if err != nil {
		t.Fatal(err)
	}
	actor := identity.User{ID: uuid.New(), Role: identity.RoleAdmin}
	reviewedAt := clock.now

	register := func(sourceID, brand, model, title string) RegisteredKnowledge {
		t.Helper()
		content := []byte("temperature error safety guidance")
		registered, registerErr := service.RegisterSource(context.Background(), RegisterKnowledgeSourceCommand{
			Actor: actor, SourceID: sourceID, Title: title, Publisher: brand, CanonicalURL: "https://example.test/" + sourceID,
			RetrievedAt: clock.now, Revision: "fixed-1", License: "GPL-3.0-only", AllowedUse: "index and cite",
			DeclaredSHA256: hashBytes(content), ApplicableBrands: []string{brand}, ApplicableModels: []string{model},
			DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved,
			ReviewerID: &actor.ID, ReviewedAt: &reviewedAt, ContentType: "text/plain", Content: content,
		})
		if registerErr != nil {
			t.Fatal(registerErr)
		}
		if err := service.StartRevision(context.Background(), actor, registered.Revision.ID); err != nil {
			t.Fatal(err)
		}
		chunkText := "temperature error safety guidance"
		chunk := knowledge.Chunk{
			ID: uuid.New(), RevisionID: registered.Revision.ID, ChunkIndex: 0, Title: "Safety", Section: "Temperature",
			Content: chunkText, ContentHash: hashBytes([]byte(chunkText)), Language: "en", ParserVersion: "docling-test-1",
		}
		parsed := knowledge.ParsedDocument{
			RevisionID: registered.Revision.ID, ContentSHA256: registered.Revision.ContentSHA256, ParserVersion: "docling-test-1",
			Quality: knowledge.QualityReport{Pages: 1, ModelMatched: true, LicenseRegistered: true}, Chunks: []knowledge.Chunk{chunk},
			Embeddings: []knowledge.Embedding{{ChunkID: chunk.ID, Model: "BAAI/bge-m3", ModelVersion: "test-1", Dimensions: 1024, Vector: make([]float32, 1024), BatchID: "batch-1", Normalized: true, CreatedAt: clock.now}},
		}
		if err := service.CommitParsedRevision(context.Background(), actor, registered.Revision.ID, parsed); err != nil {
			t.Fatal(err)
		}
		return registered
	}

	creality := register("creality-ender-slice", "Creality", "Ender-3 V2 (4.2.7 mainboard)", "Creality Ender-3 V2")
	register("prusa-independent-slice", "Prusa", "MK4", "Prusa MK4")

	hits, err := service.Search(context.Background(), actor, knowledge.SearchQuery{
		Text: "temperature error", Brand: "Creality", Model: "Ender-3 V2 (4.2.7 mainboard)", Limit: 10,
	})
	if err != nil || len(hits) != 1 || hits[0].RevisionID != creality.Revision.ID || hits[0].ApplicableBrands[0] != "Creality" {
		t.Fatalf("Creality slice search = %#v, %v", hits, err)
	}
	if hits, err := service.Search(context.Background(), actor, knowledge.SearchQuery{
		Text: "temperature error", Brand: "Creality", Model: "Ender-3 V2 (4.2.2 mainboard)", Limit: 10,
	}); err != nil || len(hits) != 0 {
		t.Fatalf("wrong mainboard search = %#v, %v", hits, err)
	}
	if hits, err := service.Search(context.Background(), actor, knowledge.SearchQuery{
		Text: "temperature error", Brand: "Creality", Model: "MK4", Limit: 10,
	}); err != nil || len(hits) != 0 {
		t.Fatalf("cross-brand model search = %#v, %v", hits, err)
	}

	genericContent := []byte("generic firmware calibration context")
	generic, err := service.RegisterSource(context.Background(), RegisterKnowledgeSourceCommand{
		Actor: actor, SourceID: "generic-firmware-context", Title: "Generic firmware context", Publisher: "Klipper",
		CanonicalURL: "https://example.test/generic-firmware-context", RetrievedAt: clock.now, Revision: "fixed-1",
		License: "GPL-3.0-only", AllowedUse: "index and cite", DeclaredSHA256: hashBytes(genericContent),
		DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved,
		ReviewerID: &actor.ID, ReviewedAt: &reviewedAt, KnowledgeLayer: knowledge.LayerFirmwareEcosystem,
		ContentType: "text/plain", Content: genericContent,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.StartRevision(context.Background(), actor, generic.Revision.ID); err != nil {
		t.Fatal(err)
	}
	genericChunkText := "generic firmware calibration context"
	genericChunk := knowledge.Chunk{ID: uuid.New(), RevisionID: generic.Revision.ID, ChunkIndex: 0, Title: "Generic", Section: "Document", Content: genericChunkText, ContentHash: hashBytes([]byte(genericChunkText)), Language: "en", ParserVersion: "docling-test-1"}
	if err := service.CommitParsedRevision(context.Background(), actor, generic.Revision.ID, knowledge.ParsedDocument{
		RevisionID: generic.Revision.ID, ContentSHA256: generic.Revision.ContentSHA256, ParserVersion: "docling-test-1",
		Quality:    knowledge.QualityReport{Pages: 1, ModelMatched: true, LicenseRegistered: true},
		Chunks:     []knowledge.Chunk{genericChunk},
		Embeddings: []knowledge.Embedding{{ChunkID: genericChunk.ID, Model: "BAAI/bge-m3", ModelVersion: "test-1", Dimensions: 1024, Vector: make([]float32, 1024), BatchID: "batch-generic", Normalized: true, CreatedAt: clock.now}},
	}); err != nil {
		t.Fatal(err)
	}
	if hits, err := service.Search(context.Background(), actor, knowledge.SearchQuery{Text: "generic firmware", Brand: "Prusa", Model: "MK4", Limit: 10}); err != nil || len(hits) != 0 {
		t.Fatalf("unknown model must not receive generic firmware evidence = %#v, %v", hits, err)
	}
	if hits, err := service.Search(context.Background(), actor, knowledge.SearchQuery{Text: "generic firmware", Limit: 10}); err != nil || len(hits) != 1 || hits[0].KnowledgeLayer != knowledge.LayerFirmwareEcosystem {
		t.Fatalf("unscoped firmware search = %#v, %v", hits, err)
	}
}

func hashBytes(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

type failingObjectStore struct{}

func (failingObjectStore) Put(context.Context, string, string, []byte) (StoredObject, error) {
	return StoredObject{}, errors.New("simulated object store failure")
}

func (failingObjectStore) PresignGet(context.Context, string, time.Duration) (string, error) {
	return "", errors.New("simulated object store failure")
}

func TestKnowledgeRegistrationDoesNotWriteBusinessRowsWhenObjectStoreFails(t *testing.T) {
	clock := fixedClock{now: time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)}
	store := memory.NewStore()
	service, err := NewKnowledgeService(KnowledgeServiceOptions{Store: store, Objects: failingObjectStore{}, Clock: clock, IDs: &incrementingIDs{}})
	if err != nil {
		t.Fatal(err)
	}
	actor := identity.User{ID: uuid.New(), Role: identity.RoleAdmin}
	content := []byte("object failure fixture")
	_, err = service.RegisterSource(context.Background(), RegisterKnowledgeSourceCommand{
		Actor: actor, SourceID: "object-failure", Title: "Object failure", Publisher: "Fixture", CanonicalURL: "https://example.test/object-failure", RetrievedAt: clock.now,
		Revision: "v1", License: "test", AllowedUse: "test", DeclaredSHA256: hashBytes(content), DocumentType: "manual", Language: "en",
		Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ReviewerID: &actor.ID, ReviewedAt: &clock.now, ContentType: "text/plain", Content: content,
	})
	if err == nil || !strings.Contains(err.Error(), "simulated object store failure") {
		t.Fatalf("expected object store failure, got %v", err)
	}
	contentHash := hashBytes(content)
	sourceUUID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("devicepilot:knowledge:source\x00object-failure\x00v1\x00manual\x00"))
	revisionUUID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("devicepilot:knowledge:revision\x00"+sourceUUID.String()+"\x00v1\x00manual\x00"+contentHash))
	if _, err := store.GetKnowledgeRevision(context.Background(), actor, revisionUUID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("object failure left a business row: %v", err)
	}
}

type recordingQueryEmbedder struct {
	embedding knowledge.QueryEmbedding
	err       error
	calls     int
	texts     []string
}

func (e *recordingQueryEmbedder) EmbedQuery(_ context.Context, text string) (knowledge.QueryEmbedding, error) {
	e.calls++
	e.texts = append(e.texts, text)
	if e.err != nil {
		return knowledge.QueryEmbedding{}, e.err
	}
	return e.embedding, nil
}

func TestKnowledgeSearchUsesQueryEmbeddingAndSafeFallbacks(t *testing.T) {
	clock := fixedClock{now: time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)}
	store := memory.NewStore()
	embedder := &recordingQueryEmbedder{embedding: knowledge.QueryEmbedding{Model: "BAAI/bge-m3", ModelVersion: "test-1", Dimensions: 1024, Vector: make([]float32, 1024), Normalized: true}}
	service, err := NewKnowledgeService(KnowledgeServiceOptions{Store: store, Objects: memory.NewObjectStore(), Clock: clock, IDs: &incrementingIDs{}, QueryEmbedder: embedder})
	if err != nil {
		t.Fatal(err)
	}
	actor := identity.User{ID: uuid.New(), Role: identity.RoleAdmin}
	reviewedAt := clock.now
	content := []byte("query embedding temperature safety")
	registered, err := service.RegisterSource(context.Background(), RegisterKnowledgeSourceCommand{
		Actor: actor, SourceID: "query-embedding-fixture", Title: "Query embedding fixture", Publisher: "Fixture", CanonicalURL: "https://example.test/query-embedding",
		RetrievedAt: clock.now, Revision: "v1", License: "test", AllowedUse: "test", DeclaredSHA256: hashBytes(content), ApplicableBrands: []string{"Marlin"},
		ApplicableModels: []string{"Reference-1"}, DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved,
		ReviewerID: &actor.ID, ReviewedAt: &reviewedAt, ContentType: "text/plain", Content: content,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.StartRevision(context.Background(), actor, registered.Revision.ID); err != nil {
		t.Fatal(err)
	}
	chunkText := "temperature safety"
	chunk := knowledge.Chunk{ID: uuid.New(), RevisionID: registered.Revision.ID, ChunkIndex: 0, Title: "Safety", Section: "Temperature", Content: chunkText, ContentHash: hashBytes([]byte(chunkText)), Language: "en", ParserVersion: "docling-test-1"}
	parsed := knowledge.ParsedDocument{
		RevisionID: registered.Revision.ID, ContentSHA256: registered.Revision.ContentSHA256, ParserVersion: "docling-test-1",
		Quality: knowledge.QualityReport{Pages: 1, ModelMatched: true, LicenseRegistered: true}, Chunks: []knowledge.Chunk{chunk},
		Embeddings: []knowledge.Embedding{{ChunkID: chunk.ID, Model: "BAAI/bge-m3", ModelVersion: "test-1", Dimensions: 1024, Vector: make([]float32, 1024), BatchID: "query-batch", Normalized: true, CreatedAt: clock.now}},
	}
	if err := service.CommitParsedRevision(context.Background(), actor, registered.Revision.ID, parsed); err != nil {
		t.Fatal(err)
	}

	hits, err := service.Search(context.Background(), actor, knowledge.SearchQuery{Text: "temperature", Limit: 5})
	if err != nil || len(hits) != 1 || embedder.calls != 1 || len(embedder.texts) != 1 || embedder.texts[0] != "temperature" {
		t.Fatalf("text search = %#v, %v; embedder = %#v", hits, err, embedder)
	}

	providedVector := make([]float32, 1024)
	if _, err := service.Search(context.Background(), actor, knowledge.SearchQuery{Embedding: providedVector, EmbeddingModel: "BAAI/bge-m3", EmbeddingModelVersion: "test-1", Limit: 5}); err != nil {
		t.Fatalf("caller-provided vector search failed: %v", err)
	}
	if embedder.calls != 1 {
		t.Fatalf("caller-provided vector invoked query embedder: %d", embedder.calls)
	}

	var mode knowledge.RetrievalMode
	var failure knowledge.EmbeddingFailure
	observed := WithRetrievalObserver(context.Background(), func(m knowledge.RetrievalMode, reason knowledge.EmbeddingFailure) {
		mode, failure = m, reason
	})
	embedder.err = knowledge.EmbeddingQueueTimeout
	if hits, err := service.Search(observed, actor, knowledge.SearchQuery{Text: "temperature", Limit: 5}); err != nil || len(hits) != 1 {
		t.Fatalf("keyword fallback = %#v, %v", hits, err)
	}
	if mode != knowledge.RetrievalTextFallback || failure != knowledge.EmbeddingQueueTimeout {
		t.Fatalf("retrieval observation = %q, %q", mode, failure)
	}

	mode = ""
	cancelled, cancel := context.WithCancel(observed)
	cancel()
	if _, err := service.Search(cancelled, actor, knowledge.SearchQuery{Text: "temperature", Limit: 5}); !errors.Is(err, context.Canceled) || mode != "" {
		t.Fatalf("cancelled search = %v, observed mode %q", err, mode)
	}
	beforeSectionCalls := embedder.calls
	if hits, err := service.Search(context.Background(), actor, knowledge.SearchQuery{Section: "Temperature", Limit: 5}); err != nil || len(hits) != 1 {
		t.Fatalf("section-only search = %#v, %v", hits, err)
	}
	if embedder.calls != beforeSectionCalls {
		t.Fatalf("section-only search invoked query embedder: before=%d after=%d", beforeSectionCalls, embedder.calls)
	}
}

type failingRegisterKnowledgeStore struct {
	KnowledgeStore
	registerErr error
}

func (s *failingRegisterKnowledgeStore) RegisterKnowledgeAndEnqueue(ctx context.Context, source knowledge.SourceRegistration, document knowledge.Document, revision knowledge.DocumentRevision, entry audit.Entry, args ParseRevisionArgs) (KnowledgeRegistrationOutcome, error) {
	if s.registerErr != nil {
		return KnowledgeRegistrationOutcome{}, s.registerErr
	}
	return s.KnowledgeStore.RegisterKnowledgeAndEnqueue(ctx, source, document, revision, entry, args)
}

func (s *failingRegisterKnowledgeStore) RegisterKnowledgeAndEnqueueIdempotent(ctx context.Context, source knowledge.SourceRegistration, document knowledge.Document, revision knowledge.DocumentRevision, entry audit.Entry, args ParseRevisionArgs, idempotencyKey, requestHash string) (KnowledgeRegistrationOutcome, error) {
	if s.registerErr != nil {
		return KnowledgeRegistrationOutcome{}, s.registerErr
	}
	return s.KnowledgeStore.RegisterKnowledgeAndEnqueueIdempotent(ctx, source, document, revision, entry, args, idempotencyKey, requestHash)
}

type stubDocumentParser struct{}

func (stubDocumentParser) Parse(context.Context, DocumentParseRequest) (knowledge.ParsedDocument, error) {
	return knowledge.ParsedDocument{}, errors.New("parser should not be called")
}

func TestKnowledgeRegisterSourceCleansUpUnreferencedObjectOnStoreFailure(t *testing.T) {
	clock := fixedClock{now: time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)}
	baseStore := memory.NewStore()
	failingStore := &failingRegisterKnowledgeStore{KnowledgeStore: baseStore, registerErr: errors.New("simulated db commit failure")}
	objects := memory.NewObjectStore()
	service, err := NewKnowledgeService(KnowledgeServiceOptions{Store: failingStore, Objects: objects, Clock: clock, IDs: &incrementingIDs{}})
	if err != nil {
		t.Fatal(err)
	}
	actor := identity.User{ID: uuid.New(), Role: identity.RoleAdmin}
	reviewedAt := clock.now
	content := []byte("cleanup-on-failure fixture")
	cmd := RegisterKnowledgeSourceCommand{
		Actor: actor, SourceID: "cleanup-source", Title: "Cleanup source", Publisher: "Fixture", CanonicalURL: "https://example.test/cleanup",
		RetrievedAt: clock.now, Revision: "v1", License: "CC BY", AllowedUse: "index", DeclaredSHA256: hashBytes(content),
		DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved,
		ReviewerID: &actor.ID, ReviewedAt: &reviewedAt, ContentType: "text/plain", Content: content,
	}

	if _, err := service.RegisterSource(context.Background(), cmd); err == nil {
		t.Fatal("expected RegisterSource to fail when store fails")
	}

	contentHash := hashBytes(content)
	sourceUUID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("devicepilot:knowledge:source\x00cleanup-source\x00v1\x00manual\x00"))
	revisionUUID := uuid.NewSHA1(uuid.NameSpaceURL, []byte("devicepilot:knowledge:revision\x00"+sourceUUID.String()+"\x00v1\x00manual\x00"+contentHash))
	expectedKey := "knowledge/cleanup-source/" + revisionUUID.String() + "/" + contentHash
	if _, err := objects.PresignGet(context.Background(), expectedKey, time.Minute); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected unreferenced object to be deleted after DB failure, PresignGet err = %v", err)
	}

	// Now allow registration to commit, then simulate a subsequent failure for
	// the same deterministic object key: the already-referenced object must NOT be deleted.
	failingStore.registerErr = nil
	registered, err := service.RegisterSource(context.Background(), cmd)
	if err != nil {
		t.Fatalf("RegisterSource commit failed: %v", err)
	}
	failingStore.registerErr = domain.ErrIdempotencyConflict
	if _, err := service.RegisterSource(context.Background(), cmd); !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}
	if _, err := objects.PresignGet(context.Background(), registered.Revision.ObjectKey, time.Minute); err != nil {
		t.Fatalf("referenced object was wrongly deleted on subsequent failure: %v", err)
	}
}

func TestKnowledgeProcessRevisionPropagatesNotFoundWhenObjectMissing(t *testing.T) {
	clock := fixedClock{now: time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)}
	store := memory.NewStore()
	objects := memory.NewObjectStore()
	service, err := NewKnowledgeService(KnowledgeServiceOptions{Store: store, Objects: objects, Clock: clock, IDs: &incrementingIDs{}})
	if err != nil {
		t.Fatal(err)
	}
	actor := identity.User{ID: uuid.New(), Role: identity.RoleAdmin}
	reviewedAt := clock.now
	content := []byte("missing-object fixture")
	registered, err := service.RegisterSource(context.Background(), RegisterKnowledgeSourceCommand{
		Actor: actor, SourceID: "missing-object-source", Title: "Missing object", Publisher: "Fixture", CanonicalURL: "https://example.test/missing",
		RetrievedAt: clock.now, Revision: "v1", License: "CC BY", AllowedUse: "index", DeclaredSHA256: hashBytes(content),
		DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved,
		ReviewerID: &actor.ID, ReviewedAt: &reviewedAt, ContentType: "text/plain", Content: content,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := objects.Delete(context.Background(), registered.Revision.ObjectKey); err != nil {
		t.Fatal(err)
	}
	args, err := NewParseRevisionArgs(registered.Revision.ID)
	if err != nil {
		t.Fatal(err)
	}
	err = service.ProcessRevision(context.Background(), actor, args, stubDocumentParser{}, "docling-v1")
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected domain.ErrNotFound when object is missing, got %v", err)
	}
	rev, err := store.GetKnowledgeRevisionAdmin(context.Background(), actor, registered.Revision.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rev.Revision.Status != knowledge.RevisionFailed {
		t.Fatalf("expected revision status failed, got %s", rev.Revision.Status)
	}
}
