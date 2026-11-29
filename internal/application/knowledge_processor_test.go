package application_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	. "github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

func TestProcessRevisionPresignsAuthorizedObjectAndCommitsParserResult(t *testing.T) {
	clock := fixedClock{now: time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)}
	store := memory.NewStore()
	objects := memory.NewObjectStore()
	service, err := NewKnowledgeService(KnowledgeServiceOptions{Store: store, Objects: objects, Clock: clock, IDs: &incrementingIDs{}})
	if err != nil {
		t.Fatal(err)
	}
	operator := identity.User{ID: uuid.New(), Role: identity.RoleAdmin}
	content := []byte("authorized parser input")
	registered, err := service.RegisterSource(context.Background(), RegisterKnowledgeSourceCommand{
		Actor: operator, SourceID: "processor-fixture", Title: "Processor fixture", Publisher: "Test publisher", CanonicalURL: "https://example.test/processor", RetrievedAt: clock.now, Revision: "v1", License: "CC BY", AllowedUse: "index", DeclaredSHA256: hashBytes(content), ApplicableModels: []string{"Reference-1"}, DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ReviewerID: &operator.ID, ReviewedAt: &clock.now, ContentType: "text/plain", Content: content,
	})
	if err != nil {
		t.Fatal(err)
	}
	args, err := NewParseRevisionArgs(registered.Revision.ID)
	if err != nil {
		t.Fatal(err)
	}
	parser := DocumentParserFunc(func(_ context.Context, request DocumentParseRequest) (knowledge.ParsedDocument, error) {
		if request.RevisionID != registered.Revision.ID || !strings.HasPrefix(request.ObjectURL, "memory://") || request.ContentSHA256 != registered.Revision.ContentSHA256 {
			t.Fatalf("unexpected parser request: %+v", request)
		}
		text := "temperature safety"
		chunk := knowledge.Chunk{ID: uuid.New(), RevisionID: request.RevisionID, ChunkIndex: 0, Title: "Safety", Section: "Temperature", Content: text, ContentHash: hashBytes([]byte(text)), Language: request.Language, ParserVersion: request.ParserVersion}
		return knowledge.ParsedDocument{RevisionID: request.RevisionID, ContentSHA256: request.ContentSHA256, ParserVersion: request.ParserVersion, Quality: knowledge.QualityReport{Pages: 1, ModelMatched: true, LicenseRegistered: true}, Chunks: []knowledge.Chunk{chunk}, Embeddings: []knowledge.Embedding{{ChunkID: chunk.ID, Model: "BAAI/bge-m3", ModelVersion: "test", Dimensions: 1024, Vector: make([]float32, 1024), BatchID: "batch-1", Normalized: true, CreatedAt: clock.now}}}, nil
	})
	if err := service.ProcessRevision(context.Background(), operator, args, parser, "docling-test-1"); err != nil {
		t.Fatal(err)
	}
	hits, err := service.Search(context.Background(), operator, knowledge.SearchQuery{Text: "temperature safety", Model: "Reference-1", Limit: 5})
	if err != nil || len(hits) != 1 || hits[0].RevisionID != registered.Revision.ID {
		t.Fatalf("processed revision search = %#v, %v", hits, err)
	}
	if err := service.ProcessRevision(context.Background(), operator, args, parser, "docling-test-1"); err != nil {
		t.Fatalf("completed revision replay failed: %v", err)
	}
}
