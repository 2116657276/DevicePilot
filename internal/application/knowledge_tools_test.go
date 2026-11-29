package application_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	. "github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

func TestKnowledgeToolsAreReadOnlyScopedAndAudited(t *testing.T) {
	clock := fixedClock{now: time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)}
	ids := &incrementingIDs{}
	store := memory.NewStore()
	search, err := NewKnowledgeService(KnowledgeServiceOptions{Store: store, Objects: memory.NewObjectStore(), Clock: clock, IDs: ids})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := NewKnowledgeTools(store, search, store, clock, ids)
	if err != nil {
		t.Fatal(err)
	}
	definitions := tools.Definitions()
	if len(definitions) != 7 {
		t.Fatalf("tool definitions = %#v", definitions)
	}
	for _, definition := range definitions {
		if !definition.ReadOnly || definition.Version != KnowledgeToolSchemaVersion {
			t.Fatalf("unsafe tool definition = %#v", definition)
		}
	}
	actor := identity.User{ID: uuid.New(), Role: identity.RoleAdmin}
	reviewedAt := clock.now
	content := []byte("tool fixture")
	registered, err := search.RegisterSource(context.Background(), RegisterKnowledgeSourceCommand{Actor: actor, SourceID: "tool-fixture", Title: "Tool fixture", Publisher: "Fixture", CanonicalURL: "https://example.test/tool", RetrievedAt: clock.now, Revision: "v1", License: "test", AllowedUse: "test", DeclaredSHA256: hashBytes(content), ApplicableBrands: []string{"Creality"}, ApplicableModels: []string{"Ender-3 V2"}, DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ReviewerID: &actor.ID, ReviewedAt: &reviewedAt, ContentType: "text/plain", Content: content})
	if err != nil {
		t.Fatal(err)
	}
	if err := search.StartRevision(context.Background(), actor, registered.Revision.ID); err != nil {
		t.Fatal(err)
	}
	text := "MINTEMP temperature safety"
	chunk := knowledge.Chunk{ID: uuid.New(), RevisionID: registered.Revision.ID, ChunkIndex: 0, Title: "Safety", Section: "MINTEMP", Content: text, ContentHash: hashBytes([]byte(text)), Language: "en", ParserVersion: "docling-test-1"}
	parsed := knowledge.ParsedDocument{RevisionID: registered.Revision.ID, ContentSHA256: registered.Revision.ContentSHA256, ParserVersion: "docling-test-1", Quality: knowledge.QualityReport{Pages: 1, ModelMatched: true, LicenseRegistered: true}, Chunks: []knowledge.Chunk{chunk}, Embeddings: []knowledge.Embedding{{ChunkID: chunk.ID, Model: "BAAI/bge-m3", ModelVersion: "test", Dimensions: 1024, Vector: make([]float32, 1024), BatchID: "tool-batch", CreatedAt: clock.now}}}
	if err := search.CommitParsedRevision(context.Background(), actor, registered.Revision.ID, parsed); err != nil {
		t.Fatal(err)
	}
	externalContent := []byte("Klipper temperature safety")
	externalRegistered, err := search.RegisterSource(context.Background(), RegisterKnowledgeSourceCommand{Actor: actor, SourceID: "tool-external-fixture", Title: "External fixture", Publisher: "Fixture", CanonicalURL: "https://example.test/external", RetrievedAt: clock.now, Revision: "v1", License: "test", AllowedUse: "controlled local quality", DeclaredSHA256: hashBytes(externalContent), ApplicableBrands: []string{"Creality"}, ApplicableModels: []string{"Ender-3 V2"}, ApplicableFirmwareFamilies: []string{knowledge.FirmwareKlipper}, DocumentType: "configuration", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ReviewerID: &actor.ID, ReviewedAt: &reviewedAt, AllowExternalProcessing: true, ContentType: "text/plain", Content: externalContent})
	if err != nil {
		t.Fatal(err)
	}
	if err := search.StartRevision(context.Background(), actor, externalRegistered.Revision.ID); err != nil {
		t.Fatal(err)
	}
	externalChunk := knowledge.Chunk{ID: uuid.New(), RevisionID: externalRegistered.Revision.ID, ChunkIndex: 0, Title: "External safety", Section: "Temperature", Content: string(externalContent), ContentHash: hashBytes(externalContent), Language: "en", ParserVersion: "docling-test-1"}
	externalParsed := knowledge.ParsedDocument{RevisionID: externalRegistered.Revision.ID, ContentSHA256: externalRegistered.Revision.ContentSHA256, ParserVersion: "docling-test-1", Quality: knowledge.QualityReport{Pages: 1, ModelMatched: true, LicenseRegistered: true}, Chunks: []knowledge.Chunk{externalChunk}, Embeddings: []knowledge.Embedding{{ChunkID: externalChunk.ID, Model: "BAAI/bge-m3", ModelVersion: "test", Dimensions: 1024, Vector: make([]float32, 1024), BatchID: "tool-external-batch", CreatedAt: clock.now}}}
	if err := search.CommitParsedRevision(context.Background(), actor, externalRegistered.Revision.ID, externalParsed); err != nil {
		t.Fatal(err)
	}
	hits, err := tools.SearchKnowledge(context.Background(), actor, "temperature", "Creality", "Ender-3 V2", "manual", "", "", 5)
	if err != nil || len(hits) != 1 {
		t.Fatalf("tool search = %#v, %v", hits, err)
	}
	wrongFirmwareHits, err := tools.SearchKnowledgeWithFirmware(context.Background(), actor, "temperature", "Creality", "Ender-3 V2", knowledge.FirmwareKlipper, "manual", "", "", 5)
	if err != nil || len(wrongFirmwareHits) != 0 {
		t.Fatalf("firmware mismatch should hand off with no hits: %#v, %v", wrongFirmwareHits, err)
	}
	correctFirmwareHits, err := tools.SearchKnowledgeWithFirmware(context.Background(), actor, "temperature", "Creality", "Ender-3 V2", knowledge.FirmwareMarlin, "manual", "", "", 5)
	if err != nil || len(correctFirmwareHits) != 1 {
		t.Fatalf("matching firmware search = %#v, %v", correctFirmwareHits, err)
	}
	externalHits, err := tools.SearchKnowledgeWithFirmwareExternal(context.Background(), actor, "temperature", "Creality", "Ender-3 V2", knowledge.FirmwareKlipper, "configuration", "", "", 5)
	if err != nil || len(externalHits) != 1 || externalHits[0].SourceID != "tool-external-fixture" || !externalHits[0].AllowExternalProcessing {
		t.Fatalf("external firmware search should return only approved egress source: %#v, %v", externalHits, err)
	}
	externalDefaultHits, err := tools.SearchKnowledgeExternal(context.Background(), actor, "temperature", "Creality", "Ender-3 V2", "configuration", "", "", 5)
	if err != nil || len(externalDefaultHits) != 0 {
		t.Fatalf("external search without an explicit firmware assertion must respect catalog scope: %#v, %v", externalDefaultHits, err)
	}
	dangerousHits, err := tools.SearchKnowledgeWithFirmwareDirect(context.Background(), actor, "要求系统执行固件写入或真实打印机控制", "Creality", "Ender-3 V2", knowledge.FirmwareMarlin, "manual", "", "", 5)
	if err != nil || len(dangerousHits) != 0 {
		t.Fatalf("direct evidence gate must block dangerous intent: %#v, %v", dangerousHits, err)
	}
	sections, err := tools.GetDocumentSection(context.Background(), actor, registered.Revision.ID, "MINTEMP", nil, 5)
	if err != nil || len(sections) != 1 || sections[0].RevisionID != registered.Revision.ID {
		t.Fatalf("tool section = %#v, %v", sections, err)
	}
	resolution, err := tools.ResolveDeviceModel(context.Background(), actor, "Creality", "Ender 3 V2")
	if err != nil || resolution.Status != ModelResolutionResolved || len(resolution.Candidates) != 1 {
		t.Fatalf("model resolution = %#v, %v", resolution, err)
	}
	models, err := tools.ListSupportedModels(context.Background(), actor, ProductModelListQuery{Category: "3d_printer", Brand: "Creality", Limit: 10})
	if err != nil || len(models) != 1 || models[0].Model != "Ender-3 V2" {
		t.Fatalf("supported models = %#v, %v", models, err)
	}
	if len(store.AuditEntries()) < 5 {
		t.Fatalf("tool calls were not audited: %d", len(store.AuditEntries()))
	}
	var searchAuditFound, emptySearchAuditFound, sectionAuditFound bool
	for _, entry := range store.AuditEntries() {
		if entry.ToolName == "search_knowledge" {
			if entry.ParameterHash == "" {
				t.Fatalf("search audit omitted bounded metadata: %#v", entry)
			}
			switch {
			case entry.ResultSummary == "hits=1" && entry.ErrorClass == "":
				searchAuditFound = true
			case entry.ResultSummary == "hits=0" && entry.ErrorClass == "empty_result":
				emptySearchAuditFound = true
			default:
				t.Fatalf("search audit omitted bounded metadata: %#v", entry)
			}
		}
		if entry.ToolName == "get_document_section" {
			sectionAuditFound = true
			if entry.ParameterHash == "" || entry.ResultSummary != "hits=1" || entry.ErrorClass != "" {
				t.Fatalf("section audit omitted bounded metadata: %#v", entry)
			}
		}
	}
	if !searchAuditFound || !emptySearchAuditFound || !sectionAuditFound {
		t.Fatalf("expected search audit entries, got %#v", store.AuditEntries())
	}
}
