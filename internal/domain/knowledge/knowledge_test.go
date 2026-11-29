package knowledge_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

func TestSourceValidationRequiresTraceableProvenance(t *testing.T) {
	now := time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)
	contentHash := hash("registered material")
	owner := uuid.New()
	reviewer := uuid.New()
	value := knowledge.SourceRegistration{ID: uuid.New(), SourceID: "marlin-reference", Title: "Reference", Publisher: "Publisher", CanonicalURL: "https://example.test/reference", RetrievedAt: now, Revision: "v1", License: "CC BY", AllowedUse: "index and cite", ContentSHA256: contentHash, Visibility: knowledge.VisibilityPrivate, OwnerID: &owner, ReviewStatus: knowledge.ReviewApproved, ReviewerID: &reviewer, ReviewedAt: &now, CreatedAt: now}
	if err := value.Validate(); err != nil {
		t.Fatalf("valid source rejected: %v", err)
	}
	value.CanonicalURL = "file:///private/reference.pdf"
	if !errors.Is(value.Validate(), domain.ErrValidation) {
		t.Fatalf("invalid source URL was accepted")
	}
}

func TestDocumentValidationUsesSupportedParserMediaTypes(t *testing.T) {
	now := time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)
	for _, mediaType := range []string{"application/pdf", "text/html", "text/markdown", "text/plain", "text/yaml", "application/ini", "text/x-c++"} {
		document := knowledge.Document{ID: uuid.New(), SourceID: uuid.New(), DocumentType: "manual", FileMediaType: mediaType, Language: "en", CreatedAt: now}
		if err := document.Validate(); err != nil {
			t.Fatalf("supported media type %q rejected: %v", mediaType, err)
		}
	}
	for _, mediaType := range []string{"application/json", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "image/png", "text/plain; charset=utf-8", "text/plain; charset=utf-8; malformed"} {
		document := knowledge.Document{ID: uuid.New(), SourceID: uuid.New(), DocumentType: "manual", FileMediaType: mediaType, Language: "en", CreatedAt: now}
		if !errors.Is(document.Validate(), domain.ErrValidation) {
			t.Fatalf("unsupported media type %q was accepted", mediaType)
		}
	}
}

func TestRevisionStateMachineAndParsedShape(t *testing.T) {
	now := time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)
	revision := knowledge.DocumentRevision{ID: uuid.New(), DocumentID: uuid.New(), Revision: "v1", ContentSHA256: hash("source"), ObjectKey: "knowledge/source/v1/hash", Status: knowledge.RevisionPending, CreatedAt: now, UpdatedAt: now}
	if err := revision.Transition(knowledge.RevisionProcessing, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := revision.Transition(knowledge.RevisionActive, now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(revision.Transition(knowledge.RevisionProcessing, now.Add(3*time.Minute)), domain.ErrInvalidTransition) {
		t.Fatalf("active revision was allowed to reprocess")
	}
	chunk := knowledge.Chunk{ID: uuid.New(), RevisionID: revision.ID, ChunkIndex: 0, Title: "Safety", Section: "Temperature", Content: "Stop the device before inspection", ContentHash: hash("Stop the device before inspection"), Language: "en", ParserVersion: "docling-test-1"}
	parsed := knowledge.ParsedDocument{RevisionID: revision.ID, ContentSHA256: revision.ContentSHA256, ParserVersion: "docling-test-1", Quality: knowledge.QualityReport{Pages: 1, ModelMatched: true, LicenseRegistered: true}, Chunks: []knowledge.Chunk{chunk}, Embeddings: []knowledge.Embedding{{ChunkID: chunk.ID, Model: "BAAI/bge-m3", ModelVersion: "v1", Dimensions: 1024, Vector: make([]float32, 1024), BatchID: "batch-1", CreatedAt: now}}}
	if err := parsed.ValidateAgainst(revision); err != nil {
		t.Fatalf("valid parsed document rejected: %v", err)
	}
	parsed.Chunks[0].ContentHash = hash("tampered")
	if !errors.Is(parsed.ValidateAgainst(revision), domain.ErrConflict) {
		t.Fatalf("tampered chunk hash was accepted")
	}
}

func TestSearchQueryAndQueryEmbeddingValidation(t *testing.T) {
	validVector := make([]float32, 1024)
	validEmbedding := knowledge.QueryEmbedding{
		Model: "BAAI/bge-m3", ModelVersion: "test-1", Dimensions: 1024,
		Vector: validVector, Normalized: true,
	}
	if err := validEmbedding.Validate(); err != nil {
		t.Fatalf("valid query embedding rejected: %v", err)
	}

	invalidEmbeddings := []knowledge.QueryEmbedding{
		{Model: "", ModelVersion: "test-1", Dimensions: 1024, Vector: validVector, Normalized: true},
		{Model: "BAAI/bge-m3", ModelVersion: "", Dimensions: 1024, Vector: validVector, Normalized: true},
		{Model: "BAAI/bge-m3", ModelVersion: "test-1", Dimensions: 1023, Vector: validVector, Normalized: true},
		{Model: "BAAI/bge-m3", ModelVersion: "test-1", Dimensions: 1024, Vector: validVector, Normalized: false},
		{Model: "BAAI/bge-m3", ModelVersion: "test-1", Dimensions: 1024, Vector: []float32{1}, Normalized: true},
	}
	for index, value := range invalidEmbeddings {
		if !errors.Is(value.Validate(), domain.ErrValidation) {
			t.Fatalf("invalid query embedding %d was accepted", index)
		}
	}
	withNonFinite := knowledge.QueryEmbedding{
		Model: "BAAI/bge-m3", ModelVersion: "test-1", Dimensions: 1024,
		Vector: append([]float32{float32(math.NaN())}, validVector[1:]...), Normalized: true,
	}
	if !errors.Is(withNonFinite.Validate(), domain.ErrValidation) {
		t.Fatalf("non-finite query vector was accepted")
	}

	validQueries := []knowledge.SearchQuery{
		{Text: "temperature", Limit: 1},
		{Section: "Safety", Limit: 50},
		{Text: "temperature", FirmwareFamily: knowledge.FirmwareMarlin, Limit: 10},
		{Embedding: validVector, EmbeddingModel: "BAAI/bge-m3", EmbeddingModelVersion: "test-1", Limit: 10},
	}
	for index, query := range validQueries {
		if err := query.Validate(); err != nil {
			t.Fatalf("valid search query %d rejected: %v", index, err)
		}
	}

	invalidQueries := []knowledge.SearchQuery{
		{},
		{Text: strings.Repeat("x", 6001)},
		{Text: "text", Limit: 0},
		{Text: "text", Limit: 51},
		{Text: "text", Limit: -1},
		{Text: "text", EmbeddingModel: "BAAI/bge-m3"},
		{Text: "text", Embedding: []float32{1}, EmbeddingModel: "BAAI/bge-m3", EmbeddingModelVersion: "test-1"},
		{Text: "text", Embedding: append([]float32{float32(math.Inf(1))}, validVector[1:]...), EmbeddingModel: "BAAI/bge-m3", EmbeddingModelVersion: "test-1"},
		{Text: "text", FirmwareFamily: "smoothieware", Limit: 10},
	}
	for index, query := range invalidQueries {
		if !errors.Is(query.Validate(), domain.ErrValidation) {
			t.Fatalf("invalid search query %d was accepted", index)
		}
	}
}

func TestControlledTermsAreReviewedAndDoNotWidenIdentityFilters(t *testing.T) {
	rules := knowledge.ControlledTermRules()
	if len(rules) != 3 {
		t.Fatalf("controlled term rule count = %d, want 3", len(rules))
	}
	for _, rule := range rules {
		if rule.Reviewer != "a6094f4c-654b-4dba-afaf-ce26dc3761d5" || len(rule.CaseIDs) == 0 || rule.Rationale == "" {
			t.Fatalf("untraceable controlled term rule: %#v", rule)
		}
	}
	original := "Klipper 配置文件应如何组织？"
	expanded := knowledge.ExpandControlledTerms(original)
	if expanded == original || !strings.Contains(expanded, "Mainsail") || !strings.Contains(expanded, "NppFTP") {
		t.Fatalf("reviewed term expansion missing: %q", expanded)
	}
	keyword := knowledge.KeywordSearchText(expanded)
	if strings.ContainsAny(keyword, "配文件如何组织") || !strings.Contains(keyword, "Mainsail") {
		t.Fatalf("keyword channel did not isolate reviewed aliases: %q", keyword)
	}
	if got := knowledge.ControlledTermKeywordText(original); got != "Mainsail Fluidd NppFTP" {
		t.Fatalf("controlled keyword channel = %q", got)
	}
	if got := knowledge.ExpandControlledTerms("普通温度问题"); got != "普通温度问题" {
		t.Fatalf("unreviewed query was expanded: %q", got)
	}
}

func TestFirmwareScopeValidation(t *testing.T) {
	now := time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)
	value := knowledge.SourceRegistration{
		ID: uuid.New(), SourceID: "fixed-marlin", Title: "Marlin", Publisher: "Marlin Firmware",
		CanonicalURL: "https://example.test/marlin", RetrievedAt: now, Revision: "commit-fixed",
		License: "GPL-3.0", AllowedUse: "local index and citation", ContentSHA256: hash("marlin"),
		ApplicableFirmwareFamilies: []string{knowledge.FirmwareMarlin}, ApplicableFirmwareVersions: []string{"2.1.2.7"},
		Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewPending, CreatedAt: now,
	}
	if err := value.Validate(); err != nil {
		t.Fatalf("valid firmware scope rejected: %v", err)
	}
	value.ApplicableFirmwareFamilies = []string{"smoothieware"}
	if !errors.Is(value.Validate(), domain.ErrValidation) {
		t.Fatalf("unknown firmware family was accepted")
	}
	value.ApplicableFirmwareFamilies = []string{knowledge.FirmwareMarlin}
	value.ApplicableFirmwareVersions = []string{""}
	if !errors.Is(value.Validate(), domain.ErrValidation) {
		t.Fatalf("empty firmware version was accepted")
	}
}

func hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
