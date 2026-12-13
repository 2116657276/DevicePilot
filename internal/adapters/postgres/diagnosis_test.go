package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

func TestBuildValidateCitationQueryUsesStrposAndOptionalChunkHash(t *testing.T) {
	var store Store
	actor := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
	deviceID := uuid.New()
	chunkID := uuid.New()
	base := diagnosis.Citation{
		DocumentID: uuid.New(),
		RevisionID: uuid.New(),
		Section:    "MINTEMP",
		SourceURL:  "https://example.test/manual",
		Excerpt:    "100% thermal_runaway",
	}

	t.Run("uses strpos instead of LIKE to defend against wildcard injection", func(t *testing.T) {
		query, args := store.buildValidateCitationQuery(actor, deviceID, base)
		if !strings.Contains(query, "strpos(c.content, $4) > 0") {
			t.Fatalf("expected strpos check in query, got:\n%s", query)
		}
		if strings.Contains(strings.ToUpper(query), " LIKE ") {
			t.Fatalf("query must not use LIKE wildcard matching:\n%s", query)
		}
		if strings.Contains(query, "AND c.id =") || strings.Contains(query, "content_hash") {
			t.Fatalf("empty chunk_id/content_hash should not add extra predicates:\n%s", query)
		}
		if len(args) != 8 {
			t.Fatalf("args len = %d, want 8", len(args))
		}
		if args[3] != base.Excerpt {
			t.Fatalf("excerpt arg = %v, want %q", args[3], base.Excerpt)
		}
	})

	t.Run("binds chunk_id UUID and content_hash when provided", func(t *testing.T) {
		citation := base
		citation.ChunkID = chunkID.String()
		citation.ContentHash = "  " + strings.Repeat("A", 64) + "  "

		query, args := store.buildValidateCitationQuery(actor, deviceID, citation)
		if !strings.Contains(query, "AND c.id = $9") {
			t.Fatalf("expected chunk_id predicate $9, got:\n%s", query)
		}
		if !strings.Contains(query, "AND lower(c.content_hash) = lower($10)") {
			t.Fatalf("expected content_hash predicate $10, got:\n%s", query)
		}
		if len(args) != 10 {
			t.Fatalf("args len = %d, want 10", len(args))
		}
		gotChunkID, ok := args[8].(uuid.UUID)
		if !ok || gotChunkID != chunkID {
			t.Fatalf("chunk_id arg = %#v, want %s", args[8], chunkID)
		}
		if args[9] != strings.Repeat("A", 64) {
			t.Fatalf("content_hash arg = %#v, want trimmed hash", args[9])
		}
	})

	t.Run("ignores non-UUID chunk_id while still binding content_hash", func(t *testing.T) {
		citation := base
		citation.ChunkID = "chunk-placeholder"
		citation.ContentHash = strings.Repeat("b", 64)

		query, args := store.buildValidateCitationQuery(actor, deviceID, citation)
		if strings.Contains(query, "AND c.id =") {
			t.Fatalf("non-UUID chunk_id must not bind c.id predicate:\n%s", query)
		}
		if !strings.Contains(query, "AND lower(c.content_hash) = lower($9)") {
			t.Fatalf("expected content_hash predicate $9, got:\n%s", query)
		}
		if len(args) != 9 {
			t.Fatalf("args len = %d, want 9", len(args))
		}
	})
}

func TestGetRecentDiagnosticMessagesValidation(t *testing.T) {
	store := &Store{}
	_, err := store.GetRecentDiagnosticMessages(context.Background(), identity.User{ID: uuid.New()}, uuid.New(), 0)
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("limit=0 err = %v, want %v", err, domain.ErrValidation)
	}
}

func TestValidateCitationsAndRecentMessagesIntegration(t *testing.T) {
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
	actor := identity.User{
		ID:          uuid.New(),
		Email:       "cite-recent-" + uuid.NewString() + "@example.test",
		DisplayName: "Citation & Recent Tester",
		Role:        identity.RoleCustomer,
		CreatedAt:   now,
	}
	deviceID := uuid.New()
	otherDeviceID := uuid.New()
	sourceID := uuid.New()
	documentID := uuid.New()
	revisionID := uuid.New()
	chunkID := uuid.New()
	sessionID := uuid.New()
	contentHash := strings.Repeat("a", 64)
	chunkContent := "Check thermistor wiring when MINTEMP appears on Ender-3 V2."

	if _, err := store.Pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at) VALUES ($1, $2, 'integration', $3, $4, $5)`, actor.ID, actor.Email, actor.DisplayName, actor.Role, now); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool.Exec(ctx, `DELETE FROM diagnostic_messages WHERE session_id = $1`, sessionID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM diagnostic_sessions WHERE id = $1`, sessionID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM document_chunks WHERE id = $1`, chunkID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM document_revisions WHERE id = $1`, revisionID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM knowledge_documents WHERE id = $1`, documentID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM knowledge_sources WHERE id = $1`, sourceID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM devices WHERE id IN ($1, $2)`, deviceID, otherDeviceID)
		_, _ = store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, actor.ID)
	})

	if _, err := store.Pool.Exec(ctx, `INSERT INTO devices (id, owner_id, brand, model, serial_number, notes, created_at) VALUES ($1, $2, 'Creality', 'Ender-3 V2', $3, '', $4), ($5, $2, 'Prusa', 'MK4', $6, '', $4)`, deviceID, actor.ID, "sn-1-"+actor.ID.String(), now, otherDeviceID, "sn-2-"+actor.ID.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO knowledge_sources (id, source_id, title, publisher, canonical_url, terms_url, retrieved_at, revision, license, allowed_use, content_sha256, applicable_brands, applicable_models, allow_external_processing, review_status, created_at, visibility, knowledge_layer) VALUES ($1, $2, 'Ender Manual', 'Creality', 'https://example.test/ender', 'https://example.test/terms', $3, 'v1', 'MIT', 'support', $4, '["Creality"]'::jsonb, '["Ender-3 V2"]'::jsonb, true, 'approved', $3, 'public', 'exact_model')`, sourceID, "src-"+sourceID.String(), now, contentHash); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO knowledge_documents (id, source_id, document_type, file_media_type, language, created_at) VALUES ($1, $2, 'manual', 'text/plain', 'en', $3)`, documentID, sourceID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO document_revisions (id, document_id, revision, content_sha256, status, parser_version, applicable_models, created_at, object_key, updated_at, knowledge_layer) VALUES ($1, $2, 'v1', $3, 'active', 'test-1', '["Ender-3 V2"]'::jsonb, $4, 'knowledge/test', $4, 'exact_model')`, revisionID, documentID, contentHash, now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO document_chunks (id, revision_id, chunk_index, title, section, page, content, content_hash, language, parser_version) VALUES ($1, $2, 0, 'Thermal', 'MINTEMP', 1, $3, $4, 'en', 'test-1')`, chunkID, revisionID, chunkContent, contentHash); err != nil {
		t.Fatal(err)
	}

	validCitation := diagnosis.Citation{
		DocumentID:  documentID,
		RevisionID:  revisionID,
		ChunkID:     chunkID.String(),
		ContentHash: contentHash,
		Title:       "Thermal",
		Section:     "MINTEMP",
		SourceURL:   "https://example.test/ender",
		Excerpt:     "MINTEMP appears",
	}
	if err := store.ValidateCitations(ctx, actor, deviceID, []diagnosis.Citation{validCitation}); err != nil {
		t.Fatalf("valid citation failed: %v", err)
	}

	// Wildcard injection with % or _ must NOT match via strpos.
	wildcardCitation := validCitation
	wildcardCitation.Excerpt = "%"
	if err := store.ValidateCitations(ctx, actor, deviceID, []diagnosis.Citation{wildcardCitation}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("percent wildcard citation err = %v, want %v", err, domain.ErrNotFound)
	}
	underscoreCitation := validCitation
	underscoreCitation.Excerpt = "MINTEMP_appears"
	if err := store.ValidateCitations(ctx, actor, deviceID, []diagnosis.Citation{underscoreCitation}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("underscore wildcard citation err = %v, want %v", err, domain.ErrNotFound)
	}

	// Tampered content_hash must be rejected.
	badHash := validCitation
	badHash.ContentHash = strings.Repeat("b", 64)
	if err := store.ValidateCitations(ctx, actor, deviceID, []diagnosis.Citation{badHash}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("tampered hash err = %v, want %v", err, domain.ErrNotFound)
	}

	// Wrong chunk_id must be rejected.
	badChunk := validCitation
	badChunk.ChunkID = uuid.NewString()
	if err := store.ValidateCitations(ctx, actor, deviceID, []diagnosis.Citation{badChunk}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("wrong chunk_id err = %v, want %v", err, domain.ErrNotFound)
	}

	// Cross-device applicability must be rejected.
	if err := store.ValidateCitations(ctx, actor, otherDeviceID, []diagnosis.Citation{validCitation}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-device citation err = %v, want %v", err, domain.ErrNotFound)
	}

	// Keyword widening must still obey both the revision scope and the SQL-shaped input guard.
	query := knowledge.SearchQuery{Text: "thermistor nonexistentterm", RevisionID: revisionID, Limit: 3}
	hits, err := store.SearchKnowledge(ctx, actor, query)
	if err != nil || len(hits) != 1 || hits[0].ChunkID != chunkID {
		t.Fatalf("scoped partial-keyword hits = %#v, err = %v", hits, err)
	}
	query.Text = "' OR 1=1 --"
	hits, err = store.SearchKnowledge(ctx, actor, query)
	if err != nil || len(hits) != 0 {
		t.Fatalf("SQL-shaped query hits = %#v, err = %v", hits, err)
	}

	// Test GetRecentDiagnosticMessages with 10 messages, limit=8 -> returns sequences 3..10 ascending.
	if _, err := store.Pool.Exec(ctx, `INSERT INTO diagnostic_sessions (id, device_id, owner_id, status, created_at, updated_at) VALUES ($1, $2, $3, 'active', $4, $4)`, sessionID, deviceID, actor.ID, now); err != nil {
		t.Fatal(err)
	}
	resultBytes, err := json.Marshal(diagnosis.Result{Summary: "turn"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 10; i++ {
		if _, err := store.Pool.Exec(ctx, `INSERT INTO diagnostic_messages (id, session_id, actor_id, content, result_json, result_hash, idempotency_key, created_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, uuid.New(), sessionID, actor.ID, "turn", resultBytes, contentHash, uuid.NewString(), now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	recent, err := store.GetRecentDiagnosticMessages(ctx, actor, sessionID, 8)
	if err != nil {
		t.Fatalf("GetRecentDiagnosticMessages: %v", err)
	}
	if len(recent) != 8 {
		t.Fatalf("recent len = %d, want 8", len(recent))
	}
	for i := 1; i < len(recent); i++ {
		if recent[i].Sequence <= recent[i-1].Sequence {
			t.Fatalf("expected ascending sequence order, got %d after %d", recent[i].Sequence, recent[i-1].Sequence)
		}
	}
	all, err := store.GetDiagnosticSessionHistory(ctx, actor, sessionID, 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	if recent[0].Sequence != all.Messages[2].Sequence || recent[7].Sequence != all.Messages[9].Sequence {
		t.Fatalf("recent sequences = [%d..%d], want [%d..%d]", recent[0].Sequence, recent[7].Sequence, all.Messages[2].Sequence, all.Messages[9].Sequence)
	}
}
