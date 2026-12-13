package postgres

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	riveradapter "github.com/2116657276/DevicePilot/internal/adapters/river"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
	"github.com/2116657276/DevicePilot/internal/platform"
)

type failingKnowledgeTaskInserter struct {
	err error
}

func (failingKnowledgeTaskInserter) EnqueueKnowledgeRevisionParseTx(context.Context, pgx.Tx, application.ParseRevisionArgs) (application.EnqueuedTask, error) {
	return application.EnqueuedTask{}, errors.New("simulated task insert failure")
}

// Set TEST_DATABASE_URL in a local/CI PostgreSQL + pgvector job to exercise the
// real adapter. The default unit gate never silently writes to a developer DB.
func TestPostgresReadinessIntegration(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	store, err := New(context.Background(), databaseURL, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	checks := store.Readiness(context.Background())
	if checks["database"] != "ok" || checks["vector"] != "ok" {
		t.Fatalf("readiness checks = %#v", checks)
	}
}

func TestPostgresListPaginationIntegration(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx := context.Background()
	store, err := New(ctx, databaseURL, 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	now := time.Now().UTC().Truncate(time.Microsecond)
	actorID := uuid.New()
	deviceOne, deviceTwo := uuid.New(), uuid.New()
	orderOne, orderTwo := uuid.New(), uuid.New()
	actor := identity.User{ID: actorID, Email: "pagination-" + actorID.String() + "@example.test", DisplayName: "Pagination Integration", Role: identity.RoleCustomer, CreatedAt: now}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at) VALUES ($1, $2, $3, $4, $5, $6)`, actor.ID, actor.Email, "integration", actor.DisplayName, actor.Role, actor.CreatedAt); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(ctx, `DELETE FROM work_orders WHERE id IN ($1, $2)`, orderOne, orderTwo)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM devices WHERE id IN ($1, $2)`, deviceOne, deviceTwo)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, actor.ID)
	})
	if _, err := store.Pool.Exec(ctx, `INSERT INTO devices (id, owner_id, brand, model, serial_number, notes, created_at) VALUES ($1, $2, 'Creality', 'Ender-3 V2', $3, '', $4), ($5, $2, 'Creality', 'Ender-3 V2', $6, '', $7)`, deviceOne, actor.ID, "pagination-1-"+actorID.String(), now.Add(-2*time.Minute), deviceTwo, "pagination-2-"+actorID.String(), now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	for _, value := range []struct {
		id, deviceID uuid.UUID
		created      time.Time
	}{
		{id: orderOne, deviceID: deviceOne, created: now.Add(-2 * time.Minute)},
		{id: orderTwo, deviceID: deviceTwo, created: now.Add(-time.Minute)},
	} {
		if _, err := store.Pool.Exec(ctx, `INSERT INTO work_orders (id, number, device_id, owner_id, status, description, priority, draft_hash, confirmation_token_hash, confirmation_expires_at, created_at, updated_at) VALUES ($1, NULL, $2, $3, 'draft', 'pagination fixture', 'normal', 'pagination-hash', $4, $5, $6, $6)`, value.id, value.deviceID, actor.ID, []byte("token-hash"), now.Add(time.Hour), value.created); err != nil {
			t.Fatal(err)
		}
	}
	devicePage, err := store.ListDevicesPage(ctx, actor, application.DeviceListQuery{Limit: 1})
	if err != nil || len(devicePage.Items) != 1 || devicePage.NextCursor == nil {
		t.Fatalf("first device page = %#v, %v", devicePage, err)
	}
	devicePage, err = store.ListDevicesPage(ctx, actor, application.DeviceListQuery{After: devicePage.NextCursor, Limit: 1})
	if err != nil || len(devicePage.Items) != 1 || devicePage.NextCursor != nil {
		t.Fatalf("second device page = %#v, %v", devicePage, err)
	}
	orderPage, err := store.ListWorkOrdersPage(ctx, actor, application.WorkOrderListQuery{Limit: 1})
	if err != nil || len(orderPage.Items) != 1 || orderPage.NextCursor == nil {
		t.Fatalf("first work order page = %#v, %v", orderPage, err)
	}
	orderPage, err = store.ListWorkOrdersPage(ctx, actor, application.WorkOrderListQuery{After: orderPage.NextCursor, Limit: 1})
	if err != nil || len(orderPage.Items) != 1 || orderPage.NextCursor != nil {
		t.Fatalf("second work order page = %#v, %v", orderPage, err)
	}
}

func TestPostgresWorkOrderEventCompensationIntegration(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx := context.Background()
	store, err := New(ctx, databaseURL, 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	now := time.Now().UTC().Truncate(time.Microsecond)
	actorID := uuid.New()
	deviceID := uuid.New()
	orderID := uuid.New()
	actor := identity.User{ID: actorID, Email: "r82-events-" + actorID.String() + "@example.test", DisplayName: "R8.2 Events", Role: identity.RoleCustomer, CreatedAt: now}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at) VALUES ($1, $2, 'integration', $3, $4, $5)`, actor.ID, actor.Email, actor.DisplayName, actor.Role, actor.CreatedAt); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(ctx, `DELETE FROM work_order_events WHERE work_order_id = $1`, orderID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM work_orders WHERE id = $1`, orderID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM devices WHERE id = $1`, deviceID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, actor.ID)
	})
	if _, err := store.Pool.Exec(ctx, `INSERT INTO devices (id, owner_id, brand, model, serial_number, notes, created_at) VALUES ($1, $2, 'Creality', 'Ender-3 V2', $3, '', $4)`, deviceID, actor.ID, "r82-events-"+actorID.String(), now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO work_orders (id, number, device_id, owner_id, status, description, priority, draft_hash, confirmation_token_hash, confirmation_expires_at, confirmation_consumed_at, created_at, updated_at) VALUES ($1, $2, $3, $4, 'submitted', 'R8.2 event fixture', 'normal', 'r82-event-hash', $5, $6, $6, $7, $7)`, orderID, "R82-"+actorID.String()[:8], deviceID, actor.ID, []byte("consumed"), now.Add(time.Hour), now); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 3; index++ {
		if _, err := store.Pool.Exec(ctx, `INSERT INTO work_order_events (work_order_id, type, actor_id, from_status, to_status, data, created_at) VALUES ($1, $2, $3, 'submitted', 'submitted', $4, $5)`, orderID, "r82_event_"+strconv.Itoa(index), actor.ID, []byte(`{"index":0}`), now.Add(time.Duration(index)*time.Millisecond)); err != nil {
			t.Fatal(err)
		}
	}
	first, err := store.ListWorkOrderEvents(ctx, actor, orderID, application.WorkOrderEventQuery{Limit: 1})
	if err != nil || len(first.Events) != 1 || !first.HasMore || first.NextSequence != first.Events[0].Sequence {
		t.Fatalf("first event page = %#v, %v", first, err)
	}
	second, err := store.ListWorkOrderEvents(ctx, actor, orderID, application.WorkOrderEventQuery{AfterSequence: first.NextSequence, Limit: 2})
	if err != nil || len(second.Events) != 2 || second.HasMore || second.NextSequence <= first.NextSequence {
		t.Fatalf("second event page = %#v, %v", second, err)
	}
	third, err := store.ListWorkOrderEvents(ctx, actor, orderID, application.WorkOrderEventQuery{AfterSequence: second.NextSequence, Limit: 2})
	if err != nil || len(third.Events) != 0 || third.NextSequence != second.NextSequence {
		t.Fatalf("empty event page = %#v, %v", third, err)
	}
	other := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
	if _, err := store.ListWorkOrderEvents(ctx, other, orderID, application.WorkOrderEventQuery{Limit: 10}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("invisible event page error = %v", err)
	}
}

func TestPostgresKnowledgeIngestionIntegration(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx := context.Background()
	store, err := New(ctx, databaseURL, 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	queue, err := riveradapter.New(riveradapter.Options{Pool: store.Pool, Handler: application.UnavailableKnowledgeRevisionHandler{}})
	if err != nil {
		t.Fatal(err)
	}
	knowledgeStore := store.WithKnowledgeTaskInserter(queue)
	now := time.Now().UTC().Truncate(time.Microsecond)
	actorID := uuid.New()
	actor := identity.User{ID: actorID, Email: "knowledge-" + actorID.String() + "@example.test", DisplayName: "Knowledge Integration", Role: identity.RoleAdmin, CreatedAt: now}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at) VALUES ($1, $2, $3, $4, $5, $6)`, actor.ID, actor.Email, "integration", actor.DisplayName, actor.Role, actor.CreatedAt); err != nil {
		t.Fatal(err)
	}
	registeredTaskID := int64(0)
	defer func() {
		if registeredTaskID != 0 {
			_, _ = store.Pool.Exec(ctx, `DELETE FROM river_job WHERE id = $1`, registeredTaskID)
		}
		_, _ = store.Pool.Exec(ctx, `DELETE FROM document_embeddings WHERE chunk_id IN (SELECT c.id FROM document_chunks c JOIN document_revisions r ON r.id = c.revision_id JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources s ON s.id = d.source_id WHERE s.source_id LIKE $1)`, "pg-integration-"+actorID.String()+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM document_chunks WHERE revision_id IN (SELECT r.id FROM document_revisions r JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources s ON s.id = d.source_id WHERE s.source_id LIKE $1)`, "pg-integration-"+actorID.String()+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM idempotency_records WHERE actor_id = $1`, actor.ID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM audit_logs WHERE actor_id = $1`, actor.ID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM document_revisions WHERE document_id IN (SELECT d.id FROM knowledge_documents d JOIN knowledge_sources s ON s.id = d.source_id WHERE s.source_id LIKE $1)`, "pg-integration-"+actorID.String()+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM knowledge_documents WHERE source_id IN (SELECT id FROM knowledge_sources WHERE source_id LIKE $1)`, "pg-integration-"+actorID.String()+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM knowledge_sources WHERE source_id LIKE $1`, "pg-integration-"+actorID.String()+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, actor.ID)
	}()
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: knowledgeStore, Objects: memory.NewObjectStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{}})
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("PostgreSQL integration safety material")
	registration := application.RegisterKnowledgeSourceCommand{Actor: actor, SourceID: "pg-integration-" + actorID.String(), Title: "Integration source", Publisher: "Test publisher", CanonicalURL: "https://example.test/pg-integration", RetrievedAt: now, Revision: "v1", License: "test", AllowedUse: "test indexing", DeclaredSHA256: hashBytes(content), ApplicableBrands: []string{"Marlin"}, ApplicableModels: []string{"Reference-1"}, DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ReviewerID: &actor.ID, ReviewedAt: &now, ContentType: "text/plain", Content: content}
	registered, err := service.RegisterSource(ctx, registration)
	if err != nil {
		t.Fatal(err)
	}
	registeredTaskID = registered.Task.ID
	replayed, err := service.RegisterSource(ctx, registration)
	if err != nil {
		t.Fatalf("same source registration was not replayable: %v", err)
	}
	if replayed.Created || replayed.Revision.ID != registered.Revision.ID || replayed.Task.ID != registered.Task.ID {
		t.Fatalf("replayed registration outcome = %#v", replayed)
	}
	adminPage, err := service.ListSources(ctx, actor, application.KnowledgeSourceListQuery{Limit: 20})
	foundInAdminPage := false
	for _, item := range adminPage.Items {
		if item.Source.ID == registered.Source.ID {
			foundInAdminPage = true
			break
		}
	}
	if err != nil || !foundInAdminPage {
		t.Fatalf("admin source list = %#v, %v", adminPage, err)
	}
	adminSource, err := service.GetSource(ctx, actor, registered.Source.SourceID)
	if err != nil || len(adminSource) != 1 || adminSource[0].Revision.ID != registered.Revision.ID {
		t.Fatalf("admin source detail = %#v, %v", adminSource, err)
	}
	adminRevision, err := service.GetRevisionAdmin(ctx, actor, registered.Revision.ID)
	if err != nil || adminRevision.Revision.ID != registered.Revision.ID {
		t.Fatalf("admin revision detail = %#v, %v", adminRevision, err)
	}
	if err := service.StartRevision(ctx, actor, registered.Revision.ID); err != nil {
		t.Fatal(err)
	}
	page := 1
	chunkText := "temperature safety integration citation"
	chunk := knowledge.Chunk{ID: uuid.New(), RevisionID: registered.Revision.ID, ChunkIndex: 0, Title: "Safety", Section: "Temperature", Page: &page, Content: chunkText, ContentHash: hashBytes([]byte(chunkText)), Language: "en", ParserVersion: "docling-test-1"}
	parsed := knowledge.ParsedDocument{RevisionID: registered.Revision.ID, ContentSHA256: registered.Revision.ContentSHA256, ParserVersion: "docling-test-1", Quality: knowledge.QualityReport{Pages: 1, ModelMatched: true, LicenseRegistered: true}, Chunks: []knowledge.Chunk{chunk}, Embeddings: []knowledge.Embedding{{ChunkID: chunk.ID, Model: "BAAI/bge-m3", ModelVersion: "test-1", Dimensions: 1024, Vector: make([]float32, 1024), BatchID: "integration-batch", Normalized: true, CreatedAt: now}}}
	if err := service.CommitParsedRevision(ctx, actor, registered.Revision.ID, parsed); err != nil {
		t.Fatal(err)
	}
	if err := service.CommitParsedRevision(ctx, actor, registered.Revision.ID, parsed); err != nil {
		t.Fatalf("replayed commit failed: %v", err)
	}
	hits, err := service.Search(ctx, actor, knowledge.SearchQuery{Text: "temperature safety", Brand: "Marlin", Model: "Reference-1", Revision: "v1", Limit: 5})
	if err != nil || len(hits) != 1 || hits[0].ChunkID != chunk.ID || hits[0].Page != 1 {
		t.Fatalf("search hits = %#v, %v", hits, err)
	}
	if err := service.ValidateCitation(ctx, actor, application.KnowledgeCitation{DocumentID: registered.Document.ID, RevisionID: registered.Revision.ID, Section: "Temperature", Excerpt: "safety integration", SourceURL: registered.Source.CanonicalURL}); err != nil {
		t.Fatalf("citation validation failed: %v", err)
	}
	revoked, err := service.RevokeRevisionIdempotent(ctx, actor, registered.Revision.ID, "pg-revoke-key-000001")
	if err != nil || revoked.Revision.Status != knowledge.RevisionRevoked {
		t.Fatalf("idempotent revoke = %#v, %v", revoked, err)
	}
	revokedReplay, err := service.RevokeRevisionIdempotent(ctx, actor, registered.Revision.ID, "pg-revoke-key-000001")
	if err != nil || revokedReplay.Revision.Status != knowledge.RevisionRevoked {
		t.Fatalf("idempotent revoke replay = %#v, %v", revokedReplay, err)
	}
	if err := service.RevokeRevision(ctx, actor, registered.Revision.ID); err == nil {
		t.Fatal("revoked revision was allowed to transition again")
	}
	if _, err := service.GetRevisionAdmin(ctx, actor, registered.Revision.ID); err != nil {
		t.Fatal(err)
	}
	if hits, err := service.Search(ctx, actor, knowledge.SearchQuery{Text: "temperature safety", Brand: "Marlin", Model: "Reference-1", Revision: "v1", Limit: 5}); err != nil || len(hits) != 0 {
		t.Fatalf("revoked source search = %#v, %v", hits, err)
	}
}

func TestPostgresKnowledgeRegistrationRollsBackWhenTaskInsertFails(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx := context.Background()
	store, err := New(ctx, databaseURL, 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now().UTC().Truncate(time.Microsecond)
	actorID := uuid.New()
	actor := identity.User{ID: actorID, Email: "rollback-" + actorID.String() + "@example.test", DisplayName: "Rollback Integration", Role: identity.RoleAdmin, CreatedAt: now}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at) VALUES ($1, $2, $3, $4, $5, $6)`, actor.ID, actor.Email, "integration", actor.DisplayName, actor.Role, actor.CreatedAt); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, actor.ID) }()

	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store: store.WithKnowledgeTaskInserter(failingKnowledgeTaskInserter{}), Objects: memory.NewObjectStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{},
	})
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("transaction rollback fixture")
	sourceID := "rollback-" + actorID.String()
	_, err = service.RegisterSource(ctx, application.RegisterKnowledgeSourceCommand{
		Actor: actor, SourceID: sourceID, Title: "Rollback fixture", Publisher: "Fixture", CanonicalURL: "https://example.test/rollback", RetrievedAt: now,
		Revision: "v1", License: "test", AllowedUse: "test", DeclaredSHA256: hashBytes(content), ApplicableBrands: []string{"Marlin"}, ApplicableModels: []string{"Reference-1"},
		DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ReviewerID: &actor.ID, ReviewedAt: &now, ContentType: "text/plain", Content: content,
	})
	if err == nil || !strings.Contains(err.Error(), "simulated task insert failure") {
		t.Fatalf("expected task insert failure, got %v", err)
	}
	var count int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM knowledge_sources WHERE source_id = $1`, sourceID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("source rows survived transaction rollback: %d", count)
	}
}

func claimDiagnosticRecord(t *testing.T, ctx context.Context, store *Store, record *application.DiagnosticRecord, clock application.Clock) {
	t.Helper()
	claim, err := store.ClaimDiagnostic(ctx, record.Actor, record.IdempotencyKey, record.RequestHash, clock)
	if err != nil || claim.Token == uuid.Nil || claim.Replay != nil {
		t.Fatalf("claim diagnostic record: token acquired=%t replay=%t error=%v", claim.Token != uuid.Nil, claim.Replay != nil, err)
	}
	record.ClaimToken = claim.Token
}

func TestPostgresDiagnosticObservabilityIsTransactionalAndIdempotent(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx := context.Background()
	store, err := New(ctx, databaseURL, 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	now := time.Now().UTC().Truncate(time.Microsecond)
	actorID := uuid.New()
	deviceID := uuid.New()
	sessionID := uuid.New()
	runID := uuid.New()
	messageID := uuid.New()
	actor := identity.User{ID: actorID, Email: "r5-observability-" + actorID.String() + "@example.test", DisplayName: "R5 Observability", Role: identity.RoleCustomer, CreatedAt: now}
	_, err = store.Pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at) VALUES ($1, $2, $3, $4, $5, $6)`, actor.ID, actor.Email, "integration", actor.DisplayName, actor.Role, actor.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Pool.Exec(ctx, `INSERT INTO devices (id, owner_id, brand, model, serial_number, notes, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7)`, deviceID, actorID, "Creality", "Ender-3 V2", "r5-"+actorID.String(), "", now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Pool.Exec(ctx, `INSERT INTO diagnostic_sessions (id, device_id, owner_id, status, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6)`, sessionID, deviceID, actorID, diagnosis.SessionActive, now, now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(ctx, `DELETE FROM retrieval_citations WHERE diagnostic_message_id IN (SELECT id FROM diagnostic_messages WHERE session_id = $1)`, sessionID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM tool_executions WHERE agent_run_id IN (SELECT id FROM agent_runs WHERE session_id = $1)`, sessionID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM agent_runs WHERE session_id = $1`, sessionID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM idempotency_records WHERE actor_id = $1`, actorID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM audit_logs WHERE actor_id = $1`, actorID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM diagnostic_messages WHERE session_id = $1`, sessionID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM diagnostic_sessions WHERE id = $1`, sessionID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM devices WHERE id = $1`, deviceID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, actorID)
	})

	result := diagnosis.Result{
		Summary:        "需要人工复核设备状态。",
		Steps:          []string{"提供设备型号和完整现象。"},
		UserSteps:      []string{"不要操作高温或运动部件。"},
		Risks:          []string{"可能存在高温风险。"},
		Uncertainty:    []string{"尚未完成现场确认。"},
		ShouldEscalate: true,
		HandoffReason:  "safety_risk",
		ErrorClass:     "",
		Citations:      []diagnosis.Citation{},
		ToolSummaries: []diagnosis.ToolSummary{{
			ToolName: "search_knowledge", Status: "denied", ParameterHash: hashBytes([]byte("r5-parameters")),
			CitationCount: 0, ResultSummary: "items=0, citations=0",
		}},
		WorkOrderDraft: &diagnosis.WorkOrderDraft{DraftID: uuid.New(), DraftHash: "draft-hash", DeviceID: deviceID, Description: "请人工复核", SuggestedPriority: "normal", ConfirmationRequired: true, OneTimeConfirmationToken: "persist-me-not"},
	}
	record := application.DiagnosticRecord{
		Actor: actor, MessageID: messageID, SessionID: sessionID, DeviceID: deviceID, Content: "R5 observability fixture",
		IdempotencyKey: "r5-observability-key-0001", RequestHash: hashBytes([]byte("r5-request")), Result: result, CreatedAt: now,
		Agent: application.AgentRunRecord{
			ID: runID, Provider: "fixed", Model: "r5-fixed", SchemaVersion: "agent.result.v2", InputHash: hashBytes([]byte("r5-request")), Status: "handed_off", HandoffReason: "safety_risk",
			Runtime: "pi", Route: "handoff", ModelCalls: 3, ToolCalls: 0, ToolTurns: 1, CachedToolCalls: 1, DeferredToolCalls: 7, CancellationReason: "runtime_timeout",
			OrchestrationVersion: "pi-single.v2", SafetyPolicyVersion: "device-safety.v1", StartedAt: now, FinishedAt: now, CreatedAt: now,
		},
		Audit: audit.Entry{ID: uuid.New(), ActorID: actorID, ActorRole: actor.Role, ObjectType: "diagnostic_session", ObjectID: sessionID, Action: "send_message", DataVersion: "v1", CreatedAt: now},
	}
	clock := concurrencyClock{now}
	claimDiagnosticRecord(t, ctx, store, &record, clock)
	if _, err := store.RecordDiagnostic(ctx, record, clock); err != nil {
		t.Fatal(err)
	}
	var storedMessageJSON, storedIdempotencyJSON []byte
	if err := store.Pool.QueryRow(ctx, `SELECT result_json FROM diagnostic_messages WHERE id = $1`, messageID).Scan(&storedMessageJSON); err != nil {
		t.Fatal(err)
	}
	if err := store.Pool.QueryRow(ctx, `SELECT response_json FROM idempotency_records WHERE actor_id = $1 AND action = $2 AND idempotency_key = $3`, actorID, "diagnostic_message", record.IdempotencyKey).Scan(&storedIdempotencyJSON); err != nil {
		t.Fatal(err)
	}
	for name, stored := range map[string][]byte{"diagnostic message": storedMessageJSON, "idempotency response": storedIdempotencyJSON} {
		if strings.Contains(string(stored), "persist-me-not") || strings.Contains(string(stored), "oneTimeConfirmationToken") {
			t.Fatalf("%s persisted a one-time confirmation token: %s", name, stored)
		}
	}
	history, err := store.GetDiagnosticSessionHistory(ctx, actor, sessionID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(history.Messages) != 1 || history.Messages[0].Sequence < 1 || history.Messages[0].ID != messageID || history.NextCursor != history.Messages[0].Sequence {
		t.Fatalf("diagnostic history = %#v", history)
	}
	replayHistory, err := store.GetDiagnosticSessionHistory(ctx, actor, sessionID, history.Messages[0].Sequence, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(replayHistory.Messages) != 0 || replayHistory.NextCursor != history.Messages[0].Sequence {
		t.Fatalf("diagnostic history replay = %#v", replayHistory)
	}
	var agentRuns, messages, tools, citations int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM agent_runs WHERE id = $1`, runID).Scan(&agentRuns); err != nil {
		t.Fatal(err)
	}
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM diagnostic_messages WHERE id = $1`, messageID).Scan(&messages); err != nil {
		t.Fatal(err)
	}
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM tool_executions WHERE agent_run_id = $1`, runID).Scan(&tools); err != nil {
		t.Fatal(err)
	}
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM retrieval_citations WHERE diagnostic_message_id = $1`, messageID).Scan(&citations); err != nil {
		t.Fatal(err)
	}
	if agentRuns != 1 || messages != 1 || tools != 1 || citations != 0 {
		t.Fatalf("observability counts = runs:%d messages:%d tools:%d citations:%d", agentRuns, messages, tools, citations)
	}
	var toolCalls, toolTurns, cachedToolCalls, deferredToolCalls int
	var cancellationReason *string
	if err := store.Pool.QueryRow(ctx, `SELECT tool_calls, tool_turns, cached_tool_calls, deferred_tool_calls, cancellation_reason FROM agent_runs WHERE id = $1`, runID).Scan(&toolCalls, &toolTurns, &cachedToolCalls, &deferredToolCalls, &cancellationReason); err != nil {
		t.Fatal(err)
	}
	if toolCalls != 0 || toolTurns != 1 || cachedToolCalls != 1 || deferredToolCalls != 7 || cancellationReason == nil || *cancellationReason != "runtime_timeout" {
		t.Fatalf("pi execution metadata = calls:%d turns:%d cached:%d deferred:%d cancellation:%v", toolCalls, toolTurns, cachedToolCalls, deferredToolCalls, cancellationReason)
	}
	nonCancelled := record
	nonCancelled.MessageID = uuid.New()
	nonCancelled.IdempotencyKey = "r5-observability-key-0002"
	nonCancelled.RequestHash = hashBytes([]byte("r5-request-2"))
	nonCancelled.Result.WorkOrderDraft = nil
	nonCancelled.Agent.ID = uuid.New()
	nonCancelled.Agent.InputHash = nonCancelled.RequestHash
	nonCancelled.Agent.CancellationReason = ""
	nonCancelled.Audit.ID = uuid.New()
	claimDiagnosticRecord(t, ctx, store, &nonCancelled, clock)
	if _, err := store.RecordDiagnostic(ctx, nonCancelled, clock); err != nil {
		t.Fatal(err)
	}
	var normalCancellationReason *string
	if err := store.Pool.QueryRow(ctx, `SELECT cancellation_reason FROM agent_runs WHERE id = $1`, nonCancelled.Agent.ID).Scan(&normalCancellationReason); err != nil {
		t.Fatal(err)
	}
	if normalCancellationReason != nil {
		t.Fatalf("non-cancelled handoff persisted cancellation reason %q", *normalCancellationReason)
	}
	replay, err := store.ClaimDiagnostic(ctx, actor, record.IdempotencyKey, record.RequestHash, clock)
	if err != nil || replay.Replay == nil || replay.Replay.Summary != result.Summary {
		t.Fatalf("idempotent diagnostic replay failed: %v", err)
	}
	var replayCount int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM agent_runs WHERE id = $1`, runID).Scan(&replayCount); err != nil {
		t.Fatal(err)
	}
	if replayCount != 1 {
		t.Fatalf("idempotent replay created duplicate agent run: %d", replayCount)
	}
	conflict := record
	conflict.RequestHash = hashBytes([]byte("r5-different-request"))
	if _, err := store.ClaimDiagnostic(ctx, actor, conflict.IdempotencyKey, conflict.RequestHash, clock); !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatalf("parameter conflict error = %v", err)
	}

	rollbackRunID := uuid.New()
	rollbackMessageID := uuid.New()
	rollback := record
	rollback.MessageID = rollbackMessageID
	rollback.IdempotencyKey = "r5-observability-key-0003"
	rollback.Audit.ID = uuid.New()
	rollback.Agent.ID = rollbackRunID
	rollback.Result.ToolSummaries = []diagnosis.ToolSummary{{ToolName: "search_knowledge", Status: "success"}}
	claimDiagnosticRecord(t, ctx, store, &rollback, clock)
	if _, err := store.RecordDiagnostic(ctx, rollback, clock); err == nil || errors.Is(err, domain.ErrIdempotencyInProgress) {
		t.Fatal("missing parameter hash unexpectedly committed")
	}
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM agent_runs WHERE id = $1`, rollbackRunID).Scan(&replayCount); err != nil {
		t.Fatal(err)
	}
	if replayCount != 0 {
		t.Fatalf("failed observability transaction left agent run: %d", replayCount)
	}
	var restoredToken uuid.UUID
	if err := store.Pool.QueryRow(ctx, `SELECT claim_token FROM diagnostic_idempotency_claims WHERE actor_id = $1 AND idempotency_key = $2`, actor.ID, rollback.IdempotencyKey).Scan(&restoredToken); err != nil || restoredToken != rollback.ClaimToken {
		t.Fatalf("observability rollback did not restore the claim: %v", err)
	}
}

func TestPostgresDiagnosticCitationIsPersistedAndRevalidatedAfterRevoke(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx := context.Background()
	store, err := New(ctx, databaseURL, 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	now := time.Now().UTC().Truncate(time.Microsecond)
	actorID := uuid.New()
	deviceID := uuid.New()
	sessionID := uuid.New()
	sourceID := uuid.New()
	documentID := uuid.New()
	revisionID := uuid.New()
	chunkID := uuid.New()
	runID := uuid.New()
	messageID := uuid.New()
	actor := identity.User{ID: actorID, Email: "r5-citation-" + actorID.String() + "@example.test", DisplayName: "R5 Citation", Role: identity.RoleCustomer, CreatedAt: now}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at) VALUES ($1, $2, $3, $4, $5, $6)`, actor.ID, actor.Email, "integration", actor.DisplayName, actor.Role, actor.CreatedAt); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO devices (id, owner_id, brand, model, serial_number, notes, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7)`, deviceID, actorID, "Creality", "Ender-3 V2", "r5-citation-"+actorID.String(), "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO diagnostic_sessions (id, device_id, owner_id, status, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6)`, sessionID, deviceID, actorID, diagnosis.SessionActive, now, now); err != nil {
		t.Fatal(err)
	}
	content := "The citation excerpt confirms the safe temperature check."
	contentHash := hashBytes([]byte(content))
	if _, err := store.Pool.Exec(ctx, `INSERT INTO knowledge_sources (id, source_id, title, publisher, canonical_url, terms_url, retrieved_at, revision, license, allowed_use, content_sha256, applicable_models, applicable_brands, allow_external_processing, review_status, reviewer_id, reviewed_at, visibility, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::jsonb, $13::jsonb, $14, $15, $16, $17, $18, $19)`, sourceID, "r5-citation-"+actorID.String(), "R5 citation source", "Fixture", "https://example.test/r5-citation", "https://example.test/r5-terms", now, "v1", "test", "test indexing", hashBytes([]byte(content)), `["Ender-3 V2"]`, `["Creality"]`, false, knowledge.ReviewApproved, actorID, now, knowledge.VisibilityPublic, now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO knowledge_documents (id, source_id, document_type, file_media_type, language, created_at) VALUES ($1, $2, $3, $4, $5, $6)`, documentID, sourceID, "manual", "text/plain", "en", now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO document_revisions (id, document_id, revision, content_sha256, object_key, status, parser_version, applicable_models, index_batch_id, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9, $10, $11)`, revisionID, documentID, "v1", hashBytes([]byte(content)), "r5-citation/object", knowledge.RevisionActive, "r5-test", `["Ender-3 V2"]`, "r5-citation-batch", now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO document_chunks (id, revision_id, chunk_index, title, section, page, content, content_hash, language, parser_version, applicable_models) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::jsonb)`, chunkID, revisionID, 0, "Temperature", "Safety", 1, content, contentHash, "en", "r5-test", `["Ender-3 V2"]`); err != nil {
		t.Fatal(err)
	}
	secondChunkID := uuid.New()
	if _, err := store.Pool.Exec(ctx, `INSERT INTO document_chunks
		(id, revision_id, chunk_index, title, section, page, content, content_hash, language, parser_version, applicable_models)
		SELECT $1, revision_id, 1, title, section, page, content, content_hash, language, parser_version, applicable_models
		FROM document_chunks WHERE id = $2`, secondChunkID, chunkID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(ctx, `DELETE FROM retrieval_citations WHERE diagnostic_message_id IN (SELECT id FROM diagnostic_messages WHERE session_id = $1)`, sessionID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM tool_executions WHERE agent_run_id IN (SELECT id FROM agent_runs WHERE session_id = $1)`, sessionID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM agent_runs WHERE session_id = $1`, sessionID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM idempotency_records WHERE actor_id = $1`, actorID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM audit_logs WHERE actor_id = $1`, actorID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM diagnostic_messages WHERE session_id = $1`, sessionID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM diagnostic_sessions WHERE id = $1`, sessionID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM document_chunks WHERE id = $1`, chunkID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM document_revisions WHERE id = $1`, revisionID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM knowledge_documents WHERE id = $1`, documentID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM knowledge_sources WHERE id = $1`, sourceID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM work_orders WHERE owner_id = $1`, actorID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM devices WHERE id = $1`, deviceID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, actorID)
	})

	citation := diagnosis.Citation{DocumentID: documentID, RevisionID: revisionID, Title: "R5 citation source", Section: "Safety", Page: 1, ChunkID: secondChunkID.String(), ContentHash: contentHash, SourceURL: "https://example.test/r5-citation", Excerpt: "citation excerpt"}
	result := diagnosis.Result{Summary: "已找到可访问的固定引用。", Steps: []string{"先核对设备状态。"}, UserSteps: []string{"保持设备处于安全状态。"}, Risks: []string{"现场状态仍需人工确认。"}, Uncertainty: []string{"固定测试资料不替代现场判断。"}, Citations: []diagnosis.Citation{citation}, ToolSummaries: []diagnosis.ToolSummary{{ToolName: "search_knowledge", Status: "success", ParameterHash: hashBytes([]byte("r5-citation-parameters")), CitationCount: 1, ResultSummary: "items=1, citations=1"}}}
	record := application.DiagnosticRecord{Actor: actor, MessageID: messageID, SessionID: sessionID, DeviceID: deviceID, Content: "R5 citation fixture", IdempotencyKey: "r5-citation-key-0001", RequestHash: hashBytes([]byte("r5-citation-request-1")), Result: result, CreatedAt: now, Agent: application.AgentRunRecord{ID: runID, Provider: "fixed", Model: "r5-fixed", SchemaVersion: "agent.result.v1", InputHash: hashBytes([]byte("r5-citation-request-1")), Status: "succeeded", StartedAt: now, FinishedAt: now, CreatedAt: now}, Audit: audit.Entry{ID: uuid.New(), ActorID: actorID, ActorRole: actor.Role, ObjectType: "diagnostic_session", ObjectID: sessionID, Action: "send_message", DataVersion: "v1", CreatedAt: now}}
	draftID := uuid.New()
	record.Draft = &workorder.WorkOrder{
		ID: draftID, DeviceID: deviceID, OwnerID: actor.ID, Status: workorder.StatusDraft, Description: "Inspect the fixture",
		Priority: workorder.PriorityNormal, DraftHash: "fixture-draft", ConfirmationTokenHash: []byte("fixture-hash"),
		ConfirmationExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now,
	}
	claimDiagnosticRecord(t, ctx, store, &record, concurrencyClock{now})
	stale := record
	clock := concurrencyClock{now.Add(121 * time.Second)}
	claimDiagnosticRecord(t, ctx, store, &record, clock)
	stale.MessageID, stale.Agent.ID, stale.Audit.ID = uuid.New(), uuid.New(), uuid.New()
	staleDraft := *stale.Draft
	staleDraft.ID = uuid.New()
	stale.Draft = &staleDraft
	if _, err := store.RecordDiagnostic(ctx, stale, clock); !errors.Is(err, domain.ErrIdempotencyInProgress) {
		t.Fatalf("expired claim with a valid citation and draft: %v", err)
	}
	if _, err := store.RecordDiagnostic(ctx, record, clock); err != nil {
		t.Fatal(err)
	}
	var drafts, retainedDraft, staleMessages int
	if err := store.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM work_orders WHERE owner_id = $1),
		(SELECT count(*) FROM work_orders WHERE id = $2 AND status = 'draft' AND number IS NULL),
		(SELECT count(*) FROM diagnostic_messages WHERE id = $3)`,
		actor.ID, draftID, stale.MessageID).Scan(&drafts, &retainedDraft, &staleMessages); err != nil {
		t.Fatal(err)
	}
	if drafts != 1 || retainedDraft != 1 || staleMessages != 0 {
		t.Fatalf("takeover side effects: drafts=%d retained_draft=%d stale_messages=%d", drafts, retainedDraft, staleMessages)
	}
	t.Logf("takeover preserved one winner draft and blocked the stale draft and citation")
	var citationCount, accessibleCount int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE access_checked) FROM retrieval_citations WHERE diagnostic_message_id = $1`, messageID).Scan(&citationCount, &accessibleCount); err != nil {
		t.Fatal(err)
	}
	if citationCount != 1 || accessibleCount != 1 {
		t.Fatalf("citation persistence = count:%d accessible:%d", citationCount, accessibleCount)
	}
	var citedChunkID uuid.UUID
	if err := store.Pool.QueryRow(ctx, `SELECT chunk_id FROM retrieval_citations WHERE diagnostic_message_id = $1`, messageID).Scan(&citedChunkID); err != nil || citedChunkID != secondChunkID {
		t.Fatalf("persist repeated text against the cited occurrence: expected second=%t error=%v", citedChunkID == secondChunkID, err)
	}
	t.Log("identical text on the same page persisted against the explicit second chunk ID")
	if _, err := store.Pool.Exec(ctx, `UPDATE document_revisions SET status = $1, updated_at = $2 WHERE id = $3`, knowledge.RevisionRevoked, now, revisionID); err != nil {
		t.Fatal(err)
	}
	blocked := record
	blocked.Draft = nil
	blocked.MessageID = uuid.New()
	blocked.IdempotencyKey = "r5-citation-key-0002"
	blocked.RequestHash = hashBytes([]byte("r5-citation-request-2"))
	blocked.Agent.ID = uuid.New()
	blocked.Agent.InputHash = blocked.RequestHash
	blocked.Audit.ID = uuid.New()
	claimDiagnosticRecord(t, ctx, store, &blocked, clock)
	if _, err := store.RecordDiagnostic(ctx, blocked, clock); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("revoked citation error = %v", err)
	}
	var blockedRuns, retainedCitations int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM agent_runs WHERE id = $1`, blocked.Agent.ID).Scan(&blockedRuns); err != nil {
		t.Fatal(err)
	}
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM retrieval_citations WHERE diagnostic_message_id = $1`, messageID).Scan(&retainedCitations); err != nil {
		t.Fatal(err)
	}
	if blockedRuns != 0 || retainedCitations != 1 {
		t.Fatalf("revoked citation side effects = new_runs:%d retained:%d", blockedRuns, retainedCitations)
	}
}

type hybridFixtureChunk struct {
	Title            string
	Section          string
	Content          string
	Page             int
	Vector           []float32
	ModelVersion     string
	ApplicableModels []string
}

type hybridFixtureSource struct {
	SourceID                 string
	Title                    string
	Revision                 string
	DocumentType             string
	Language                 string
	Visibility               knowledge.Visibility
	ReviewStatus             knowledge.ReviewStatus
	OwnerID                  *uuid.UUID
	AllowExternalProcessing  bool
	ApplicableFirmwareFamily string
	ApplicableBrand          string
	ApplicableModel          string
}

func TestPostgresKnowledgeHybridSearchIntegration(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx := context.Background()
	store, err := New(ctx, databaseURL, 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	queue, err := riveradapter.New(riveradapter.Options{Pool: store.Pool, Handler: application.UnavailableKnowledgeRevisionHandler{}})
	if err != nil {
		t.Fatal(err)
	}
	knowledgeStore := store.WithKnowledgeTaskInserter(queue)
	now := time.Now().UTC().Truncate(time.Microsecond)
	actorID := uuid.New()
	actor := identity.User{ID: actorID, Email: "hybrid-admin-" + actorID.String() + "@example.test", DisplayName: "Hybrid Search Admin", Role: identity.RoleAdmin, CreatedAt: now}
	privateOwnerID := uuid.New()
	privateOwner := identity.User{ID: privateOwnerID, Email: "hybrid-owner-" + privateOwnerID.String() + "@example.test", DisplayName: "Hybrid Search Owner", Role: identity.RoleCustomer, CreatedAt: now}
	for _, user := range []identity.User{actor, privateOwner} {
		if _, err := store.Pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at) VALUES ($1, $2, $3, $4, $5, $6)`, user.ID, user.Email, "integration", user.DisplayName, user.Role, user.CreatedAt); err != nil {
			t.Fatal(err)
		}
	}
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: knowledgeStore, Objects: memory.NewObjectStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{}})
	if err != nil {
		t.Fatal(err)
	}
	prefix := "hybrid-" + actorID.String()
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(ctx, `DELETE FROM river_job WHERE args->>'revision_id' IN (SELECT r.id::text FROM document_revisions r JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources s ON s.id = d.source_id WHERE s.source_id LIKE $1)`, prefix+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM document_embeddings WHERE chunk_id IN (SELECT c.id FROM document_chunks c JOIN document_revisions r ON r.id = c.revision_id JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources s ON s.id = d.source_id WHERE s.source_id LIKE $1)`, prefix+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM document_chunks WHERE revision_id IN (SELECT r.id FROM document_revisions r JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources s ON s.id = d.source_id WHERE s.source_id LIKE $1)`, prefix+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM document_revisions WHERE document_id IN (SELECT d.id FROM knowledge_documents d JOIN knowledge_sources s ON s.id = d.source_id WHERE s.source_id LIKE $1)`, prefix+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM knowledge_documents WHERE source_id IN (SELECT id FROM knowledge_sources WHERE source_id LIKE $1)`, prefix+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM knowledge_sources WHERE source_id LIKE $1`, prefix+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM idempotency_records WHERE actor_id = $1`, actor.ID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM audit_logs WHERE actor_id = $1`, actor.ID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM users WHERE id IN ($1, $2)`, actor.ID, privateOwner.ID)
	})

	publicV1 := registerHybridFixture(t, ctx, service, actor, hybridFixtureSource{
		SourceID: prefix + "-public", Title: "Hybrid public v1", Revision: "v1", DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved,
		ApplicableBrand: "Marlin", ApplicableModel: "Reference-1",
	}, []hybridFixtureChunk{
		{Title: "Temperature safety", Section: "Safety", Content: "temperature shutdown safety", Page: 1, Vector: fixedVector(0, 1), ModelVersion: "model-v1"},
		{Title: "Cooling maintenance", Section: "Cooling", Content: "cooling fan maintenance", Page: 2, Vector: fixedVector(0.99, 0.01), ModelVersion: "model-v1"},
		{Title: "Temperature calibration", Section: "Calibration", Content: "temperature sensor calibration", Page: 3, Vector: fixedVector(1, 1), ModelVersion: "model-v2"},
	})
	publicV2 := registerHybridFixture(t, ctx, service, actor, hybridFixtureSource{
		SourceID: prefix + "-public", Title: "Hybrid public v2", Revision: "v2", DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved,
		ApplicableBrand: "Marlin", ApplicableModel: "Reference-1",
	}, []hybridFixtureChunk{{Title: "Legacy temperature", Section: "Legacy", Content: "temperature legacy calibration", Page: 1, Vector: fixedVector(0, 1), ModelVersion: "model-v1"}})
	pending := registerHybridFixture(t, ctx, service, actor, hybridFixtureSource{
		SourceID: prefix + "-pending", Title: "Hybrid pending", Revision: "v1", DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewPending,
		ApplicableBrand: "Marlin", ApplicableModel: "Reference-1",
	}, []hybridFixtureChunk{{Title: "Pending temperature", Section: "Pending", Content: "temperature pending source", Page: 1, Vector: fixedVector(0, 1), ModelVersion: "model-v1"}})
	internal := registerHybridFixture(t, ctx, service, actor, hybridFixtureSource{
		SourceID: prefix + "-internal", Title: "Hybrid internal case", Revision: "v1", DocumentType: "case", Language: "en", Visibility: knowledge.VisibilityInternal, ReviewStatus: knowledge.ReviewApproved,
		ApplicableBrand: "Marlin", ApplicableModel: "Reference-1",
	}, []hybridFixtureChunk{{Title: "Internal temperature case", Section: "Case", Content: "temperature internal approved case", Page: 1, Vector: fixedVector(0, 1), ModelVersion: "model-v1"}})
	private := registerHybridFixture(t, ctx, service, actor, hybridFixtureSource{
		SourceID: prefix + "-private", Title: "Hybrid private case", Revision: "v1", DocumentType: "case", Language: "en", Visibility: knowledge.VisibilityPrivate, ReviewStatus: knowledge.ReviewApproved, OwnerID: &privateOwner.ID,
		ApplicableBrand: "Marlin", ApplicableModel: "Reference-1",
	}, []hybridFixtureChunk{{Title: "Private temperature case", Section: "Private", Content: "temperature private approved case", Page: 1, Vector: fixedVector(0, 1), ModelVersion: "model-v1"}})

	queryVector := fixedVector(0, 1)
	hits, err := service.Search(ctx, actor, knowledge.SearchQuery{Text: "temperature", Brand: "Marlin", Model: "Reference-1", Revision: "v1", DocumentType: "manual", Embedding: queryVector, EmbeddingModel: "BAAI/bge-m3", EmbeddingModelVersion: "model-v1", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 {
		t.Fatalf("hybrid RRF hits = %#v", hits)
	}
	seen := make(map[uuid.UUID]struct{}, len(hits))
	for _, hit := range hits {
		if _, exists := seen[hit.ChunkID]; exists {
			t.Fatalf("hybrid RRF returned duplicate chunk: %#v", hits)
		}
		seen[hit.ChunkID] = struct{}{}
		if hit.RevisionID != publicV1.Revision.ID || hit.DocumentType != "manual" || hit.Language != "en" || hit.ParserVersion != "docling-test-1" || hit.EmbeddingModelVersion != "model-v1" || hit.SourceURL == "" || hit.License == "" || hit.ContentHash == "" {
			t.Fatalf("hybrid hit omitted citation metadata: %#v", hit)
		}
	}
	if hits[0].ChunkIndex != 0 {
		t.Fatalf("RRF did not prioritize the chunk present in both lists: %#v", hits)
	}
	external := registerHybridFixture(t, ctx, service, actor, hybridFixtureSource{
		SourceID: prefix + "-external", Title: "Hybrid external source", Revision: "v1", DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, AllowExternalProcessing: true, ApplicableFirmwareFamily: knowledge.FirmwareKlipper,
		ApplicableBrand: "Marlin", ApplicableModel: "Reference-1",
	}, []hybridFixtureChunk{{Title: "External temperature", Section: "Safety", Content: "external temperature safety", Page: 1, Vector: fixedVector(0, 1), ModelVersion: "model-v1"}})

	versionHits, err := service.Search(ctx, actor, knowledge.SearchQuery{Text: "temperature", Revision: "v2", DocumentType: "manual", Limit: 5})
	if err != nil || len(versionHits) != 1 || versionHits[0].RevisionID != publicV2.Revision.ID {
		t.Fatalf("revision filter hits = %#v, %v", versionHits, err)
	}
	modelHits, err := service.Search(ctx, actor, knowledge.SearchQuery{Embedding: queryVector, EmbeddingModel: "BAAI/bge-m3", EmbeddingModelVersion: "model-v2", Revision: "v1", DocumentType: "manual", Limit: 5})
	if err != nil || len(modelHits) != 1 || modelHits[0].ChunkIndex != 2 || modelHits[0].EmbeddingModelVersion != "model-v2" {
		t.Fatalf("embedding model isolation hits = %#v, %v", modelHits, err)
	}
	externalHits, err := service.Search(ctx, actor, knowledge.SearchQuery{Text: "external temperature", Brand: "Marlin", Model: "Reference-1", FirmwareFamily: knowledge.FirmwareKlipper, DocumentType: "manual", ExternalEgressOnly: true, Limit: 5})
	if err != nil || len(externalHits) != 1 || externalHits[0].RevisionID != external.Revision.ID || !externalHits[0].AllowExternalProcessing {
		t.Fatalf("external egress search = %#v, %v", externalHits, err)
	}
	if filtered, err := service.Search(ctx, actor, knowledge.SearchQuery{Text: "temperature", DocumentType: "manual", Brand: "Prusa", Limit: 5}); err != nil || len(filtered) != 0 {
		t.Fatalf("brand mismatch hits = %#v, %v", filtered, err)
	}
	if filtered, err := service.Search(ctx, actor, knowledge.SearchQuery{Text: `%\' OR 1=1 --`, Limit: 5}); err != nil || len(filtered) != 0 {
		t.Fatalf("SQL-like query unexpectedly returned rows: %#v", filtered)
	}
	if filtered, err := service.Search(ctx, actor, knowledge.SearchQuery{Text: "temperature pending", RevisionID: pending.Revision.ID, Limit: 5}); err != nil || len(filtered) != 0 {
		t.Fatalf("pending source leaked into search: %#v", filtered)
	}
	if filtered, err := service.Search(ctx, identity.User{ID: uuid.New(), Role: identity.RoleCustomer}, knowledge.SearchQuery{Text: "internal approved case", DocumentType: "case", Limit: 5}); err != nil || len(filtered) != 0 {
		t.Fatalf("internal source leaked to customer: %#v", filtered)
	}
	if filtered, err := service.Search(ctx, identity.User{ID: uuid.New(), Role: identity.RoleSupportAgent}, knowledge.SearchQuery{Text: "internal approved case", DocumentType: "case", Limit: 5}); err != nil || len(filtered) != 1 || filtered[0].RevisionID != internal.Revision.ID {
		t.Fatalf("internal support search = %#v, %v", filtered, err)
	}
	if filtered, err := service.Search(ctx, privateOwner, knowledge.SearchQuery{Text: "private approved case", DocumentType: "case", Limit: 5}); err != nil || len(filtered) != 1 || filtered[0].RevisionID != private.Revision.ID {
		t.Fatalf("private owner search = %#v, %v", filtered, err)
	}
	if filtered, err := service.Search(ctx, identity.User{ID: uuid.New(), Role: identity.RoleCustomer}, knowledge.SearchQuery{Text: "private approved case", DocumentType: "case", Limit: 5}); err != nil || len(filtered) != 0 {
		t.Fatalf("private source leaked to non-owner: %#v", filtered)
	}
	if err := service.RevokeRevision(ctx, actor, publicV2.Revision.ID); err != nil {
		t.Fatal(err)
	}
	if filtered, err := service.Search(ctx, actor, knowledge.SearchQuery{Text: "temperature", Revision: "v2", Limit: 5}); err != nil || len(filtered) != 0 {
		t.Fatalf("revoked revision leaked into search: %#v", filtered)
	}

	t.Run("revision scoped vector boundaries", func(t *testing.T) {
		vectorQuery := knowledge.SearchQuery{Embedding: queryVector, EmbeddingModel: "BAAI/bge-m3", EmbeddingModelVersion: "model-v1", Limit: 10}
		for _, tc := range []struct {
			name   string
			actor  identity.User
			id     uuid.UUID
			model  string
			firm   string
			egress bool
			want   int
		}{
			{name: "unknown revision", actor: actor, id: uuid.New()},
			{name: "fewer than k", actor: actor, id: publicV1.Revision.ID, want: 2},
			{name: "wrong model", actor: actor, id: publicV1.Revision.ID, model: "wrong"},
			{name: "wrong firmware", actor: actor, id: external.Revision.ID, firm: knowledge.FirmwareMarlin},
			{name: "revoked", actor: actor, id: publicV2.Revision.ID},
			{name: "pending", actor: actor, id: pending.Revision.ID},
			{name: "private owner", actor: privateOwner, id: private.Revision.ID, want: 1},
			{name: "private non-owner", actor: actor, id: private.Revision.ID},
			{name: "egress denied", actor: actor, id: publicV1.Revision.ID, egress: true},
			{name: "egress allowed", actor: actor, id: external.Revision.ID, egress: true, want: 1},
		} {
			t.Run(tc.name, func(t *testing.T) {
				query := vectorQuery
				query.RevisionID, query.Model, query.FirmwareFamily, query.ExternalEgressOnly = tc.id, tc.model, tc.firm, tc.egress
				got, err := service.Search(ctx, tc.actor, query)
				if err != nil || len(got) != tc.want {
					t.Fatalf("got %d hits, want %d: %v", len(got), tc.want, err)
				}
				for _, hit := range got {
					if hit.RevisionID != tc.id || hit.EmbeddingModelVersion != "model-v1" {
						t.Fatalf("out of scope hit: %+v", hit)
					}
				}
			})
		}
		chunks := make([]hybridFixtureChunk, 128)
		for index := range chunks {
			chunks[index] = hybridFixtureChunk{Title: "Equal distance", Section: "Scope", Content: "Equal distance chunk " + strconv.Itoa(index), Page: index + 1, Vector: queryVector, ModelVersion: "model-v1"}
		}
		source := registerHybridFixture(t, ctx, service, actor, hybridFixtureSource{
			SourceID: prefix + "-revision-threshold", Title: "Revision threshold", Revision: "v1", DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved,
			ApplicableBrand: "Marlin", ApplicableModel: "Reference-1",
		}, chunks)
		vectorQuery.RevisionID = source.Revision.ID
		for _, total := range []int{128, 129} {
			var first uuid.UUID
			for _, k := range []int{10, 11} {
				vectorQuery.Limit = k
				got, err := service.Search(ctx, actor, vectorQuery)
				if err != nil || len(got) != vectorQuery.Limit {
					t.Fatalf("%d embeddings returned %d hits: %v", total, len(got), err)
				}
				seen := map[uuid.UUID]bool{}
				for index, hit := range got {
					if seen[hit.ChunkID] || hit.RevisionID != source.Revision.ID || hit.ChunkIndex != index {
						t.Fatalf("%d embeddings, unexpected hit %d: %+v", total, index, hit)
					}
					seen[hit.ChunkID] = true
				}
				first = got[0].ChunkID
			}
			if total == 128 {
				_, err := store.Pool.Exec(ctx, `INSERT INTO document_embeddings (chunk_id, model, model_version, dimensions, embedding, batch_id, normalized, is_active, created_at)
					SELECT chunk_id, model, model_version, dimensions, embedding, 'integration-duplicate', normalized, is_active, created_at
					FROM document_embeddings WHERE chunk_id = $1`, first)
				if err != nil {
					t.Fatal(err)
				}
			}
		}
	})
	t.Run("catalog tool with active Voron fixture", func(t *testing.T) {
		modelID := uuid.New()
		model := "V2.4 Eval " + modelID.String()
		if _, err := store.Pool.Exec(ctx, `INSERT INTO product_models (id, category, brand, family, model, firmware_family, coverage_level, status, created_at)
			VALUES ($1, '3d_printer', 'Voron', 'V2', $2, 'klipper', 'limited', 'active', $3)`, modelID, model, now); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := store.Pool.Exec(ctx, `DELETE FROM knowledge_revision_models WHERE product_model_id = $1`, modelID); err != nil {
				t.Error(err)
			}
			if _, err := store.Pool.Exec(ctx, `DELETE FROM product_models WHERE id = $1`, modelID); err != nil {
				t.Error(err)
			}
		}()
		voron := registerHybridFixture(t, ctx, service, actor, hybridFixtureSource{
			SourceID: prefix + "-voron", Title: "Voron fixture", Revision: "stage3-tool-v1", DocumentType: "manual", Language: "en",
			Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ApplicableBrand: "Voron", ApplicableModel: model, ApplicableFirmwareFamily: knowledge.FirmwareKlipper,
		}, []hybridFixtureChunk{{Title: "Bed mesh", Section: "Calibration", Content: "bed mesh calibration fixture", Page: 1, Vector: queryVector, ModelVersion: "model-v1"}})
		if _, err := store.Pool.Exec(ctx, `INSERT INTO knowledge_revision_models (revision_id, product_model_id, scope_level, created_at)
			VALUES ($1, $2, 'exact_model', $3)`, voron.Revision.ID, modelID, now); err != nil {
			t.Fatal(err)
		}
		search, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
			Store: knowledgeStore, Objects: memory.NewObjectStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, QueryEmbedder: hybridQueryEmbedder{queryVector},
		})
		if err != nil {
			t.Fatal(err)
		}
		tools, err := application.NewKnowledgeTools(store, search, store, platform.RealClock{}, platform.RandomIDs{})
		if err != nil {
			t.Fatal(err)
		}
		hits, err := tools.SearchKnowledgeWithFirmware(ctx, actor, "bed mesh calibration", "Voron", model, knowledge.FirmwareKlipper, "manual", "stage3-tool-v1", "", 1)
		if err != nil || len(hits) != 1 || hits[0].RevisionID != voron.Revision.ID || hits[0].EmbeddingModelVersion != "model-v1" {
			t.Fatalf("active Voron tool search: %+v, %v", hits, err)
		}
	})
}

type hybridQueryEmbedder struct{ vector []float32 }

func (e hybridQueryEmbedder) EmbedQuery(context.Context, string) (knowledge.QueryEmbedding, error) {
	return knowledge.QueryEmbedding{Model: "BAAI/bge-m3", ModelVersion: "model-v1", Dimensions: len(e.vector), Normalized: true, Vector: e.vector}, nil
}

func TestPostgresExternalEgressRequiresCatalogPublicApprovedScope(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx := context.Background()
	store, err := New(ctx, databaseURL, 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	queue, err := riveradapter.New(riveradapter.Options{Pool: store.Pool, Handler: application.UnavailableKnowledgeRevisionHandler{}})
	if err != nil {
		t.Fatal(err)
	}
	knowledgeStore := store.WithKnowledgeTaskInserter(queue)
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: knowledgeStore, Objects: memory.NewObjectStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	actorID := uuid.New()
	actor := identity.User{ID: actorID, Email: "egress-catalog-" + actorID.String() + "@example.test", DisplayName: "Catalog Egress Admin", Role: identity.RoleAdmin, CreatedAt: now}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at) VALUES ($1, $2, $3, $4, $5, $6)`, actor.ID, actor.Email, "integration", actor.DisplayName, actor.Role, actor.CreatedAt); err != nil {
		t.Fatal(err)
	}
	prefix := "catalog-egress-" + actorID.String()
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(ctx, `DELETE FROM river_job WHERE args->>'revision_id' IN (SELECT r.id::text FROM document_revisions r JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources s ON s.id = d.source_id WHERE s.source_id LIKE $1)`, prefix+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM document_embeddings WHERE chunk_id IN (SELECT c.id FROM document_chunks c JOIN document_revisions r ON r.id = c.revision_id JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources s ON s.id = d.source_id WHERE s.source_id LIKE $1)`, prefix+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM document_chunks WHERE revision_id IN (SELECT r.id FROM document_revisions r JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources s ON s.id = d.source_id WHERE s.source_id LIKE $1)`, prefix+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM document_revisions WHERE document_id IN (SELECT d.id FROM knowledge_documents d JOIN knowledge_sources s ON s.id = d.source_id WHERE s.source_id LIKE $1)`, prefix+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM knowledge_documents WHERE source_id IN (SELECT id FROM knowledge_sources WHERE source_id LIKE $1)`, prefix+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM knowledge_sources WHERE source_id LIKE $1`, prefix+"%")
		_, _ = store.Pool.Exec(ctx, `DELETE FROM idempotency_records WHERE actor_id = $1`, actor.ID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM audit_logs WHERE actor_id = $1`, actor.ID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, actor.ID)
	})

	var productModelID uuid.UUID
	if err := store.Pool.QueryRow(ctx, `SELECT id FROM product_models WHERE brand = 'Creality' AND model = 'Ender-3 V2' AND status <> 'retired'`).Scan(&productModelID); err != nil {
		t.Fatalf("catalog model fixture is missing: %v", err)
	}
	register := func(source hybridFixtureSource, chunks []hybridFixtureChunk) application.RegisteredKnowledge {
		source.SourceID = prefix + "-" + source.SourceID
		return registerHybridFixture(t, ctx, service, actor, source, chunks)
	}
	sourceScoped := register(hybridFixtureSource{SourceID: "source", Title: "Catalog source scope", Revision: "v1", DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ApplicableBrand: "Creality", ApplicableModel: "Ender-3 V2"}, []hybridFixtureChunk{{Title: "Catalog temperature", Section: "Safety", Content: "catalog temperature evidence source", Page: 1, Vector: fixedVector(0, 1), ModelVersion: "catalog-v1"}})
	revisionScoped := register(hybridFixtureSource{SourceID: "revision", Title: "Catalog revision scope", Revision: "v1", DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ApplicableBrand: "Creality"}, []hybridFixtureChunk{{Title: "Catalog temperature", Section: "Safety", Content: "catalog temperature evidence revision", Page: 1, Vector: fixedVector(0, 1), ModelVersion: "catalog-v1"}})
	if _, err := store.Pool.Exec(ctx, `UPDATE document_revisions SET applicable_models = $1 WHERE id = $2`, []byte(`["Ender-3 V2"]`), revisionScoped.Revision.ID); err != nil {
		t.Fatal(err)
	}
	chunkScoped := register(hybridFixtureSource{SourceID: "chunk", Title: "Catalog chunk scope", Revision: "v1", DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ApplicableBrand: "Creality"}, []hybridFixtureChunk{{Title: "Catalog temperature", Section: "Safety", Content: "catalog temperature evidence chunk", Page: 1, Vector: fixedVector(0, 1), ModelVersion: "catalog-v1", ApplicableModels: []string{"Ender-3 V2"}}})
	legacyFlag := register(hybridFixtureSource{SourceID: "legacy", Title: "Legacy external flag", Revision: "v1", DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, AllowExternalProcessing: true, ApplicableBrand: "Creality", ApplicableModel: "Ender-3 V2"}, []hybridFixtureChunk{{Title: "Catalog temperature", Section: "Safety", Content: "catalog temperature evidence legacy", Page: 1, Vector: fixedVector(0, 1), ModelVersion: "catalog-v1"}})
	register(hybridFixtureSource{SourceID: "unbound", Title: "Unbound public", Revision: "v1", DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ApplicableBrand: "Creality"}, []hybridFixtureChunk{{Title: "Catalog temperature", Section: "Safety", Content: "catalog temperature evidence unbound", Page: 1, Vector: fixedVector(0, 1), ModelVersion: "catalog-v1"}})
	register(hybridFixtureSource{SourceID: "mismatch", Title: "Mismatched public", Revision: "v1", DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved, ApplicableBrand: "Creality", ApplicableModel: "CR-10"}, []hybridFixtureChunk{{Title: "Catalog temperature", Section: "Safety", Content: "catalog temperature evidence mismatch", Page: 1, Vector: fixedVector(0, 1), ModelVersion: "catalog-v1"}})
	register(hybridFixtureSource{SourceID: "pending", Title: "Pending public", Revision: "v1", DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewPending, ApplicableBrand: "Creality", ApplicableModel: "Ender-3 V2"}, []hybridFixtureChunk{{Title: "Catalog temperature", Section: "Safety", Content: "catalog temperature evidence pending", Page: 1, Vector: fixedVector(0, 1), ModelVersion: "catalog-v1"}})
	register(hybridFixtureSource{SourceID: "internal", Title: "Internal scoped", Revision: "v1", DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityInternal, ReviewStatus: knowledge.ReviewApproved, ApplicableBrand: "Creality", ApplicableModel: "Ender-3 V2"}, []hybridFixtureChunk{{Title: "Catalog temperature", Section: "Safety", Content: "catalog temperature evidence internal", Page: 1, Vector: fixedVector(0, 1), ModelVersion: "catalog-v1"}})
	register(hybridFixtureSource{SourceID: "private", Title: "Private scoped", Revision: "v1", DocumentType: "manual", Language: "en", Visibility: knowledge.VisibilityPrivate, ReviewStatus: knowledge.ReviewApproved, OwnerID: &actor.ID, ApplicableBrand: "Creality", ApplicableModel: "Ender-3 V2"}, []hybridFixtureChunk{{Title: "Catalog temperature", Section: "Safety", Content: "catalog temperature evidence private", Page: 1, Vector: fixedVector(0, 1), ModelVersion: "catalog-v1"}})

	hits, err := service.Search(ctx, actor, knowledge.SearchQuery{Text: "catalog temperature evidence", Brand: "Creality", Model: "Ender-3 V2", ProductModelID: productModelID, ExternalEgressOnly: true, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	seen := make(map[string]bool, len(hits))
	for _, hit := range hits {
		seen[hit.SourceID] = true
	}
	for _, sourceID := range []string{sourceScoped.Source.SourceID, revisionScoped.Source.SourceID, chunkScoped.Source.SourceID, legacyFlag.Source.SourceID} {
		if !seen[sourceID] {
			t.Errorf("approved public catalog egress source %q was filtered: %#v", sourceID, hits)
		}
	}
	for _, sourceID := range []string{prefix + "-unbound", prefix + "-mismatch", prefix + "-pending", prefix + "-internal", prefix + "-private"} {
		if seen[sourceID] {
			t.Errorf("unsafe catalog egress source %q was returned: %#v", sourceID, hits)
		}
	}
	if len(hits) != 4 {
		t.Fatalf("catalog external egress hits = %#v, want four governed sources", hits)
	}
	withoutCatalog := knowledge.SearchQuery{Text: "catalog temperature evidence", Brand: "Creality", Model: "Ender-3 V2", ExternalEgressOnly: true, Limit: 20}
	flagOnlyHits, err := service.Search(ctx, actor, withoutCatalog)
	if err != nil {
		t.Fatal(err)
	}
	if len(flagOnlyHits) != 1 || flagOnlyHits[0].SourceID != legacyFlag.Source.SourceID {
		t.Fatalf("unresolved catalog query widened external egress: %#v", flagOnlyHits)
	}
}

func registerHybridFixture(t *testing.T, ctx context.Context, service *application.KnowledgeService, actor identity.User, source hybridFixtureSource, fixtureChunks []hybridFixtureChunk) application.RegisteredKnowledge {
	t.Helper()
	if len(fixtureChunks) == 0 {
		t.Fatal("hybrid fixture requires chunks")
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	contentParts := make([]string, 0, len(fixtureChunks))
	for _, fixtureChunk := range fixtureChunks {
		contentParts = append(contentParts, fixtureChunk.Content)
	}
	content := []byte(strings.Join(contentParts, "\n"))
	firmwareFamilies := []string(nil)
	if strings.TrimSpace(source.ApplicableFirmwareFamily) != "" {
		firmwareFamilies = []string{source.ApplicableFirmwareFamily}
	}
	applicableModels := []string(nil)
	if strings.TrimSpace(source.ApplicableModel) != "" {
		applicableModels = []string{source.ApplicableModel}
	}
	command := application.RegisterKnowledgeSourceCommand{
		Actor: actor, SourceID: source.SourceID, Title: source.Title, Publisher: "Integration fixture", CanonicalURL: "https://example.test/" + source.SourceID,
		RetrievedAt: now, Revision: source.Revision, License: "integration-test", AllowedUse: "test indexing", DeclaredSHA256: hashBytes(content),
		ApplicableBrands: []string{source.ApplicableBrand}, ApplicableModels: applicableModels, ApplicableFirmwareFamilies: firmwareFamilies, DocumentType: source.DocumentType, Language: source.Language,
		AllowExternalProcessing: source.AllowExternalProcessing, Visibility: source.Visibility, OwnerID: source.OwnerID, ReviewStatus: source.ReviewStatus, ContentType: "text/plain", Content: content,
	}
	if source.ReviewStatus == knowledge.ReviewApproved {
		command.ReviewerID = &actor.ID
		command.ReviewedAt = &now
	}
	registered, err := service.RegisterSource(ctx, command)
	if err != nil {
		t.Fatalf("register hybrid fixture %s/%s: %v", source.SourceID, source.Revision, err)
	}
	if err := service.StartRevision(ctx, actor, registered.Revision.ID); err != nil {
		t.Fatalf("start hybrid fixture %s/%s: %v", source.SourceID, source.Revision, err)
	}
	chunks := make([]knowledge.Chunk, 0, len(fixtureChunks))
	embeddings := make([]knowledge.Embedding, 0, len(fixtureChunks))
	for index, fixtureChunk := range fixtureChunks {
		chunkID := uuid.New()
		page := fixtureChunk.Page
		chunks = append(chunks, knowledge.Chunk{ID: chunkID, RevisionID: registered.Revision.ID, ChunkIndex: index, Title: fixtureChunk.Title, Section: fixtureChunk.Section, Page: &page, Content: fixtureChunk.Content, ContentHash: hashBytes([]byte(fixtureChunk.Content)), Language: source.Language, ParserVersion: "docling-test-1", ApplicableModels: append([]string(nil), fixtureChunk.ApplicableModels...)})
		embeddings = append(embeddings, knowledge.Embedding{ChunkID: chunkID, Model: "BAAI/bge-m3", ModelVersion: fixtureChunk.ModelVersion, Dimensions: 1024, Vector: fixtureChunk.Vector, BatchID: "hybrid-batch-" + registered.Revision.ID.String(), Normalized: true, CreatedAt: now})
	}
	parsed := knowledge.ParsedDocument{RevisionID: registered.Revision.ID, ContentSHA256: registered.Revision.ContentSHA256, ParserVersion: "docling-test-1", Quality: knowledge.QualityReport{Pages: len(fixtureChunks), ModelMatched: true, LicenseRegistered: true}, Chunks: chunks, Embeddings: embeddings}
	if err := service.CommitParsedRevision(ctx, actor, registered.Revision.ID, parsed); err != nil {
		t.Fatalf("commit hybrid fixture %s/%s: %v", source.SourceID, source.Revision, err)
	}
	return registered
}

func fixedVector(first, second float32) []float32 {
	value := make([]float32, 1024)
	value[0] = first
	value[1] = second
	return value
}
