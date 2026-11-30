package application_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	. "github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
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

type recordingKnowledgeStore struct {
	*memory.Store
	queries []knowledge.SearchQuery
}

func (s *recordingKnowledgeStore) SearchKnowledge(ctx context.Context, actor identity.User, query knowledge.SearchQuery) ([]knowledge.SearchHit, error) {
	s.queries = append(s.queries, query)
	return s.Store.SearchKnowledge(ctx, actor, query)
}

type stubQueryEmbedder struct {
	calls int
	vec   []float32
	err   error
}

func (e *stubQueryEmbedder) EmbedQuery(_ context.Context, _ string) (knowledge.QueryEmbedding, error) {
	e.calls++
	if e.err != nil {
		return knowledge.QueryEmbedding{}, e.err
	}
	return knowledge.QueryEmbedding{
		Model:        "BAAI/bge-m3",
		ModelVersion: "test",
		Dimensions:   len(e.vec),
		Vector:       append([]float32(nil), e.vec...),
		Normalized:   true,
	}, nil
}

func TestKnowledgeToolsSearchScopedSinglePassHybridRRF(t *testing.T) {
	clock := fixedClock{now: time.Date(2026, 8, 2, 0, 0, 0, 0, time.UTC)}
	ids := &incrementingIDs{}
	memStore := memory.NewStore()
	spyStore := &recordingKnowledgeStore{Store: memStore}
	vec := make([]float32, 1024)
	vec[0] = 1
	embedder := &stubQueryEmbedder{vec: vec}

	search, err := NewKnowledgeService(KnowledgeServiceOptions{
		Store:         spyStore,
		Objects:       memory.NewObjectStore(),
		Clock:         clock,
		IDs:           ids,
		QueryEmbedder: embedder,
	})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := NewKnowledgeTools(memStore, search, memStore, clock, ids)
	if err != nil {
		t.Fatal(err)
	}

	actor := identity.User{ID: uuid.New(), Role: identity.RoleAdmin}
	reviewedAt := clock.now
	content := []byte("tool hybrid fixture")
	registered, err := search.RegisterSource(context.Background(), RegisterKnowledgeSourceCommand{
		Actor:            actor,
		SourceID:         "tool-hybrid-fixture",
		Title:            "Tool hybrid fixture",
		Publisher:        "Fixture",
		CanonicalURL:     "https://example.test/hybrid",
		RetrievedAt:      clock.now,
		Revision:         "v1",
		License:          "test",
		AllowedUse:       "test",
		DeclaredSHA256:   hashBytes(content),
		ApplicableBrands: []string{"Creality"},
		ApplicableModels: []string{"Ender-3 V2"},
		DocumentType:     "manual",
		Language:         "en",
		Visibility:       knowledge.VisibilityPublic,
		ReviewStatus:     knowledge.ReviewApproved,
		ReviewerID:       &actor.ID,
		ReviewedAt:       &reviewedAt,
		ContentType:      "text/plain",
		Content:          content,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := search.StartRevision(context.Background(), actor, registered.Revision.ID); err != nil {
		t.Fatal(err)
	}
	text := "MINTEMP temperature safety"
	chunk := knowledge.Chunk{
		ID:            uuid.New(),
		RevisionID:    registered.Revision.ID,
		ChunkIndex:    0,
		Title:         "Safety",
		Section:       "MINTEMP",
		Content:       text,
		ContentHash:   hashBytes([]byte(text)),
		Language:      "en",
		ParserVersion: "docling-test-1",
	}
	parsed := knowledge.ParsedDocument{
		RevisionID:    registered.Revision.ID,
		ContentSHA256: registered.Revision.ContentSHA256,
		ParserVersion: "docling-test-1",
		Quality:       knowledge.QualityReport{Pages: 1, ModelMatched: true, LicenseRegistered: true},
		Chunks:        []knowledge.Chunk{chunk},
		Embeddings: []knowledge.Embedding{{
			ChunkID:      chunk.ID,
			Model:        "BAAI/bge-m3",
			ModelVersion: "test",
			Dimensions:   1024,
			Vector:       vec,
			BatchID:      "hybrid-batch",
			Normalized:   true,
			CreatedAt:    clock.now,
		}},
	}
	if err := search.CommitParsedRevision(context.Background(), actor, registered.Revision.ID, parsed); err != nil {
		t.Fatal(err)
	}

	// 1. Exact-model hit filling query.Limit=1 stops after a single Hybrid RRF call
	//    and MUST NOT discard the query embedding when keyword matches exist.
	hits, err := tools.SearchKnowledge(context.Background(), actor, "temperature", "Creality", "Ender-3 V2", "manual", "", "", 1)
	if err != nil || len(hits) != 1 {
		t.Fatalf("hybrid search limit=1 = %#v, %v", hits, err)
	}
	if embedder.calls != 1 {
		t.Fatalf("embedder calls = %d, want 1", embedder.calls)
	}
	if len(spyStore.queries) != 1 {
		t.Fatalf("store search calls = %d, want 1 (early stop at exact_model)", len(spyStore.queries))
	}
	if spyStore.queries[0].KnowledgeLayer != knowledge.LayerExactModel {
		t.Fatalf("layer = %q, want %q", spyStore.queries[0].KnowledgeLayer, knowledge.LayerExactModel)
	}
	if len(spyStore.queries[0].Embedding) != 1024 {
		t.Fatalf("embedding len = %d, want 1024 (embedding must not be discarded)", len(spyStore.queries[0].Embedding))
	}

	// 2. When fewer than limit hits exist, searchScoped runs at most 4 calls (single pass),
	//    all carrying the prepared embedding, with only 1 embedding call total for the search.
	spyStore.queries = nil
	hits, err = tools.SearchKnowledge(context.Background(), actor, "temperature", "Creality", "Ender-3 V2", "manual", "", "", 5)
	if err != nil || len(hits) != 1 {
		t.Fatalf("hybrid search limit=5 = %#v, %v", hits, err)
	}
	if embedder.calls != 2 {
		t.Fatalf("embedder calls = %d, want 2", embedder.calls)
	}
	if len(spyStore.queries) != 4 {
		t.Fatalf("store search calls = %d, want 4 (single pass over 4 layers)", len(spyStore.queries))
	}
	for i, q := range spyStore.queries {
		if len(q.Embedding) != 1024 {
			t.Fatalf("query[%d] embedding len = %d, want 1024", i, len(q.Embedding))
		}
	}

	// 3. Safety boundary: firmware mismatch must still return empty with 0 store calls.
	spyStore.queries = nil
	mismatchHits, err := tools.SearchKnowledgeWithFirmware(context.Background(), actor, "temperature", "Creality", "Ender-3 V2", knowledge.FirmwareKlipper, "manual", "", "", 5)
	if err != nil || len(mismatchHits) != 0 {
		t.Fatalf("firmware mismatch = %#v, %v", mismatchHits, err)
	}
	if len(spyStore.queries) != 0 {
		t.Fatalf("firmware mismatch should not query store, got %d calls", len(spyStore.queries))
	}

	// 4. Fallback when Python embedder is unavailable (domain.ErrDependency):
	//    falls back to FTS without retrying the embedder on every layer.
	embedder.err = domain.ErrDependency
	embedder.calls = 0
	spyStore.queries = nil
	ftsHits, err := tools.SearchKnowledge(context.Background(), actor, "temperature", "Creality", "Ender-3 V2", "manual", "", "", 1)
	if err != nil || len(ftsHits) != 1 {
		t.Fatalf("fts fallback = %#v, %v", ftsHits, err)
	}
	if embedder.calls != 1 {
		t.Fatalf("fts fallback embedder calls = %d, want 1", embedder.calls)
	}
	if len(spyStore.queries) != 1 || len(spyStore.queries[0].Embedding) != 0 {
		t.Fatalf("fts fallback store queries = %#v", spyStore.queries)
	}
}
