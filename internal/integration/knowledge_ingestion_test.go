package integration_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	miniosdk "github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"github.com/2116657276/DevicePilot/internal/adapters/ai"
	minioadapter "github.com/2116657276/DevicePilot/internal/adapters/minio"
	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	riveradapter "github.com/2116657276/DevicePilot/internal/adapters/river"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/platform"
)

// This test is deliberately opt-in. It exercises the real MinIO, Python HTTP
// service, River worker, and PostgreSQL path only when an explicitly isolated
// environment has been prepared; the ordinary CI gate remains deterministic.
func TestRealKnowledgeIngestion(t *testing.T) {
	if os.Getenv("TEST_REAL_KNOWLEDGE") != "1" {
		t.Skip("TEST_REAL_KNOWLEDGE=1 is required")
	}
	databaseURL := requiredEnv(t, "TEST_DATABASE_URL")
	minioEndpoint := requiredEnv(t, "TEST_MINIO_ENDPOINT")
	minioAccessKey := requiredEnv(t, "TEST_MINIO_ACCESS_KEY")
	minioSecretKey := requiredEnv(t, "TEST_MINIO_SECRET_KEY")
	minioBucket := requiredEnv(t, "TEST_MINIO_BUCKET")
	aiServiceURL := requiredEnv(t, "TEST_AI_SERVICE_URL")
	sharedSecret := requiredEnv(t, "TEST_INTERNAL_SHARED_SECRET")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	storageClient := newMinIOClient(t, minioEndpoint, minioAccessKey, minioSecretKey)
	exists, err := storageClient.BucketExists(ctx, minioBucket)
	if err != nil {
		t.Fatalf("check MinIO bucket: %v", err)
	}
	if !exists {
		t.Fatalf("MinIO bucket %q does not exist; create it explicitly before smoke tests", minioBucket)
	}
	manifestPath := requiredEnv(t, "TEST_KNOWLEDGE_MANIFEST")
	fixturePath := requiredEnv(t, "TEST_KNOWLEDGE_FILE")
	manifestBytes, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read knowledge manifest: %v", err)
	}
	manifest, err := application.ParseSourceManifest(manifestBytes)
	if err != nil {
		t.Fatalf("parse knowledge manifest: %v", err)
	}
	if manifest.ReviewStatus != knowledge.ReviewApproved {
		t.Fatalf("real smoke manifest must be approved, got %s", manifest.ReviewStatus)
	}
	content, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read knowledge fixture: %v", err)
	}
	contentSum := sha256.Sum256(content)
	contentHash := hex.EncodeToString(contentSum[:])
	if !strings.EqualFold(manifest.ContentSHA256, contentHash) {
		t.Fatalf("fixture hash %s does not match manifest %s", contentHash, manifest.ContentSHA256)
	}

	store, err := postgres.New(ctx, databaseURL, 4, 0)
	if err != nil {
		t.Fatalf("connect PostgreSQL: %v", err)
	}
	t.Cleanup(store.Close)

	now := time.Now().UTC().Truncate(time.Microsecond)
	actorID := uuid.New()
	actor := identity.User{ID: actorID, Email: "real-knowledge-" + actorID.String() + "@example.test", DisplayName: "Real Knowledge Integration", Role: identity.RoleAdmin, CreatedAt: now}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at) VALUES ($1, $2, $3, $4, $5, $6)`, actor.ID, actor.Email, "integration", actor.DisplayName, actor.Role, actor.CreatedAt); err != nil {
		t.Fatalf("create integration actor: %v", err)
	}
	t.Cleanup(func() { _, _ = store.Pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, actor.ID) })

	objectStore, err := minioadapter.New(minioEndpoint, minioAccessKey, minioSecretKey, minioBucket, false)
	if err != nil {
		t.Fatalf("build MinIO adapter: %v", err)
	}
	parser, err := ai.NewDocumentParser(ai.DocumentParserOptions{BaseURL: aiServiceURL, SharedSecret: sharedSecret, Timeout: 5 * time.Minute})
	if err != nil {
		t.Fatalf("build AI parser: %v", err)
	}
	baseService, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: store, Objects: objectStore, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}})
	if err != nil {
		t.Fatalf("build processing service: %v", err)
	}
	processor := application.KnowledgeRevisionProcessor{Service: baseService, Parser: parser, Actor: actor, ParserVersion: knowledge.DefaultDoclingParserVersion}
	queue, err := riveradapter.New(riveradapter.Options{Pool: store.Pool, Handler: processor, MaxWorkers: 1, JobTimeout: 5 * time.Minute, MaxAttempts: 2})
	if err != nil {
		t.Fatalf("build River worker: %v", err)
	}
	knowledgeStore := store.WithKnowledgeTaskInserter(queue)
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: knowledgeStore, Objects: objectStore, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}})
	if err != nil {
		t.Fatalf("build registration service: %v", err)
	}

	registration := manifest.ToRegisterCommand(actor, manifest.FileMediaType, content)
	registration.SourceID = smokeSourceID(manifest.SourceID, actorID)
	registration.ReviewerID = &actor.ID
	registration.ReviewedAt = &now
	registered, err := service.RegisterSource(ctx, registration)
	if err != nil {
		t.Fatalf("register real source: %v", err)
	}
	replayed, err := service.RegisterSource(ctx, registration)
	if err != nil {
		t.Fatalf("replay real source: %v", err)
	}
	if replayed.Created || replayed.Revision.ID != registered.Revision.ID || replayed.Task.ID != registered.Task.ID {
		t.Fatalf("replayed registration outcome = %#v", replayed)
	}

	stopQueue := func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer stopCancel()
		if err := queue.Stop(stopCtx); err != nil {
			t.Errorf("stop River worker: %v", err)
		}
	}
	t.Cleanup(func() {
		stopQueue()
		cleanupRealKnowledge(t, context.Background(), store, storageClient, minioBucket, actor.ID, registered.Source.ID, registered.Revision.ID, registered.Task.ID, registered.Object.Key)
	})

	if err := queue.Start(ctx); err != nil {
		t.Fatalf("start River worker: %v", err)
	}

	status, failureReason, err := waitForRevision(ctx, store, registered.Revision.ID)
	if err != nil {
		t.Fatalf("wait for real revision: %v", err)
	}
	if status != knowledge.RevisionActive {
		t.Fatalf("real revision status = %s, reason = %s", status, failureReason)
	}

	var termsURL, mediaType, persistedHash, license, allowedUse, visibility, reviewStatus string
	if err := store.Pool.QueryRow(ctx, `SELECT src.terms_url, d.file_media_type, src.content_sha256, src.license, src.allowed_use, src.visibility, src.review_status FROM knowledge_sources src JOIN knowledge_documents d ON d.source_id = src.id WHERE src.id = $1`, registered.Source.ID).Scan(&termsURL, &mediaType, &persistedHash, &license, &allowedUse, &visibility, &reviewStatus); err != nil {
		t.Fatalf("read persisted provenance: %v", err)
	}
	if termsURL != registration.TermsURL || mediaType != registration.ContentType || !strings.EqualFold(persistedHash, contentHash) || strings.TrimSpace(license) == "" || strings.TrimSpace(allowedUse) == "" || visibility != string(registration.Visibility) || reviewStatus != string(knowledge.ReviewApproved) {
		t.Fatalf("persisted provenance = terms %q media %q hash %q license %q use %q visibility %q review %q", termsURL, mediaType, persistedHash, license, allowedUse, visibility, reviewStatus)
	}
	var registerAuditCount int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE actor_id = $1 AND object_id = $2 AND action = 'register' AND tool_name = '' AND data_version <> ''`, actor.ID, registered.Revision.ID).Scan(&registerAuditCount); err != nil {
		t.Fatalf("read registration audit: %v", err)
	}
	if registerAuditCount != 1 {
		t.Fatalf("registration audit count = %d", registerAuditCount)
	}
	objectInfo, err := storageClient.StatObject(ctx, minioBucket, registered.Object.Key, miniosdk.StatObjectOptions{})
	if err != nil {
		t.Fatalf("stat persisted original: %v", err)
	}
	objectHash := objectInfo.Metadata.Get("X-Amz-Meta-Sha256")
	if objectInfo.Size != int64(len(content)) || !strings.EqualFold(objectHash, contentHash) || !strings.EqualFold(registered.Object.SHA256, contentHash) {
		t.Fatalf("persisted original = size %d object hash %s registered hash %s", objectInfo.Size, objectHash, registered.Object.SHA256)
	}

	var chunks, embeddings int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM document_chunks WHERE revision_id = $1`, registered.Revision.ID).Scan(&chunks); err != nil {
		t.Fatalf("count chunks: %v", err)
	}
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM document_embeddings e JOIN document_chunks c ON c.id = e.chunk_id WHERE c.revision_id = $1`, registered.Revision.ID).Scan(&embeddings); err != nil {
		t.Fatalf("count embeddings: %v", err)
	}
	if chunks == 0 || embeddings != chunks {
		t.Fatalf("real index counts = chunks %d embeddings %d", chunks, embeddings)
	}
	var model, modelVersion, batchID string
	var dimensions int
	if err := store.Pool.QueryRow(ctx, `SELECT model, model_version, dimensions, batch_id FROM document_embeddings e JOIN document_chunks c ON c.id = e.chunk_id WHERE c.revision_id = $1 AND e.is_active LIMIT 1`, registered.Revision.ID).Scan(&model, &modelVersion, &dimensions, &batchID); err != nil {
		t.Fatalf("read embedding metadata: %v", err)
	}
	if model != "BAAI/bge-m3" || strings.TrimSpace(modelVersion) == "" || dimensions != 1024 || strings.TrimSpace(batchID) == "" {
		t.Fatalf("embedding metadata = model %q version %q dimensions %d batch %q", model, modelVersion, dimensions, batchID)
	}
	if expected := os.Getenv("TEST_EMBEDDING_MODEL_VERSION"); expected != "" && modelVersion != expected {
		t.Fatalf("embedding version = %s, want %s", modelVersion, expected)
	}
	t.Logf("media=%s chunks=%d embeddings=%d model=%s version=%s dimensions=%d", mediaType, chunks, embeddings, model, modelVersion, dimensions)
	var parserVersion, indexBatchID string
	if err := store.Pool.QueryRow(ctx, `SELECT parser_version, index_batch_id FROM document_revisions WHERE id = $1`, registered.Revision.ID).Scan(&parserVersion, &indexBatchID); err != nil {
		t.Fatalf("read revision metadata: %v", err)
	}
	if strings.TrimSpace(parserVersion) == "" || parserVersion != knowledge.DefaultDoclingParserVersion || indexBatchID != batchID {
		t.Fatalf("revision metadata = parser %q batch %q, embedding batch %q", parserVersion, indexBatchID, batchID)
	}
	var taskCount int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind = $1 AND args->>'revision_id' = $2`, application.KnowledgeRevisionParseTaskKind, registered.Revision.ID.String()).Scan(&taskCount); err != nil {
		t.Fatalf("count revision tasks: %v", err)
	}
	if taskCount != 1 {
		t.Fatalf("revision task count = %d", taskCount)
	}
	if _, err := objectStore.PresignGet(ctx, registered.Object.Key, 5*time.Minute); err != nil {
		t.Fatalf("presign persisted original: %v", err)
	}

}

func TestRealCorpusCrossLanguageRetrieval(t *testing.T) {
	if os.Getenv("TEST_REAL_EXP3_RETRIEVAL") != "1" {
		t.Skip("TEST_REAL_EXP3_RETRIEVAL=1 requires an isolated, populated corpus database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	store, err := postgres.New(ctx, requiredEnv(t, "TEST_DATABASE_URL"), 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	embedder, err := ai.NewQueryEmbedder(ai.QueryEmbedderOptions{
		BaseURL:      requiredEnv(t, "TEST_AI_SERVICE_URL"),
		SharedSecret: requiredEnv(t, "TEST_INTERNAL_SHARED_SECRET"),
		Timeout:      30 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	const text = "在网页控制台里怎样用自带的编辑器打开打印机主配置文件？"
	embedding, err := embedder.EmbedQuery(ctx, text)
	if err != nil {
		t.Fatal(err)
	}
	var normSquared float64
	for _, value := range embedding.Vector {
		normSquared += float64(value) * float64(value)
	}
	if embedding.ModelVersion != ai.BGEM3Snapshot || embedding.Dimensions != 1024 ||
		!embedding.Normalized || math.Abs(normSquared-1) > 1e-3 {
		t.Fatalf("unexpected query vector metadata: version=%s dimensions=%d norm²=%f", embedding.ModelVersion, embedding.Dimensions, normSquared)
	}
	t.Logf("query model=%s version=%s dims=%d norm=%.8f", embedding.Model, embedding.ModelVersion, embedding.Dimensions, math.Sqrt(normSquared))

	actor := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
	query := knowledge.SearchQuery{
		Text: text, Brand: "Voron", Model: "V2.4", FirmwareFamily: "klipper", Language: "en",
		Revision: "commit-bf6cbd3932a58b8a57c8adf0fd72d003d9b2dc92", Limit: 5,
	}
	const target = "e25549cc-8b19-47f1-8d7e-5679cc147833"
	keywordHits, err := store.SearchKnowledge(ctx, actor, query)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(keywordHits, func(hit knowledge.SearchHit) bool { return hit.ChunkID.String() == target }) {
		t.Fatal("keyword-only control unexpectedly retrieved the cross-language target")
	}

	query.Embedding = embedding.Vector
	query.EmbeddingModel = embedding.Model
	query.EmbeddingModelVersion = embedding.ModelVersion
	hits, err := store.SearchKnowledge(ctx, actor, query)
	if err != nil {
		t.Fatal(err)
	}
	rank := slices.IndexFunc(hits, func(hit knowledge.SearchHit) bool {
		return hit.ChunkID.String() == target && hit.EmbeddingModelVersion == ai.BGEM3Snapshot &&
			strings.Contains(hit.Excerpt, "built-in printer.cfg editors")
	})
	if rank < 0 {
		t.Fatalf("English target missed by hybrid retrieval (%d results)", len(hits))
	}
	t.Logf("hybrid target=%s rank=%d/%d; keyword hits=%d", target, rank+1, len(hits), len(keywordHits))

	for _, test := range []struct{ name, brand, model, firmware string }{
		{"wrong_brand", "Prusa", "V2.4", "klipper"},
		{"wrong_model", "Voron", "Trident", "klipper"},
		{"wrong_firmware", "Voron", "V2.4", "marlin"},
	} {
		t.Run(test.name, func(t *testing.T) {
			scoped := query
			scoped.Brand, scoped.Model, scoped.FirmwareFamily = test.brand, test.model, test.firmware
			got, err := store.SearchKnowledge(ctx, actor, scoped)
			if err != nil || len(got) != 0 {
				t.Fatalf("out-of-scope query returned %d hits: %v", len(got), err)
			}
			t.Log("0 results")
		})
	}
}

func waitForRevision(ctx context.Context, store *postgres.Store, revisionID uuid.UUID) (knowledge.RevisionStatus, string, error) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		var status, failureReason string
		err := store.Pool.QueryRow(ctx, `SELECT status, failure_reason FROM document_revisions WHERE id = $1`, revisionID).Scan(&status, &failureReason)
		if err != nil {
			return "", "", err
		}
		value := knowledge.RevisionStatus(status)
		if value == knowledge.RevisionActive || value == knowledge.RevisionNeedsReview || value == knowledge.RevisionFailed {
			return value, failureReason, nil
		}
		select {
		case <-ctx.Done():
			return "", "", ctx.Err()
		case <-ticker.C:
		}
	}
}

func cleanupRealKnowledge(t *testing.T, ctx context.Context, store *postgres.Store, storageClient *miniosdk.Client, bucket string, actorID, sourceID, revisionID uuid.UUID, taskID int64, objectKey string) {
	t.Helper()
	if objectKey != "" {
		if err := storageClient.RemoveObject(ctx, bucket, objectKey, miniosdk.RemoveObjectOptions{}); err != nil {
			t.Errorf("remove real fixture object: %v", err)
		}
	}
	if taskID != 0 {
		_, _ = store.Pool.Exec(ctx, `DELETE FROM river_job WHERE id = $1`, taskID)
	}
	_, _ = store.Pool.Exec(ctx, `DELETE FROM document_embeddings WHERE chunk_id IN (SELECT id FROM document_chunks WHERE revision_id = $1)`, revisionID)
	_, _ = store.Pool.Exec(ctx, `DELETE FROM document_chunks WHERE revision_id = $1`, revisionID)
	_, _ = store.Pool.Exec(ctx, `DELETE FROM document_revisions WHERE id = $1`, revisionID)
	_, _ = store.Pool.Exec(ctx, `DELETE FROM knowledge_documents WHERE source_id = $1`, sourceID)
	_, _ = store.Pool.Exec(ctx, `DELETE FROM knowledge_sources WHERE id = $1`, sourceID)
	_, _ = store.Pool.Exec(ctx, `DELETE FROM audit_logs WHERE actor_id = $1`, actorID)
	_, _ = store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, actorID)
}

func newMinIOClient(t *testing.T, endpoint, accessKey, secretKey string) *miniosdk.Client {
	t.Helper()
	client, err := miniosdk.New(endpoint, &miniosdk.Options{Creds: credentials.NewStaticV4(accessKey, secretKey, ""), Secure: false})
	if err != nil {
		t.Fatalf("build MinIO test client: %v", err)
	}
	return client
}

func requiredEnv(t *testing.T, name string) string {
	t.Helper()
	value := os.Getenv(name)
	if value == "" {
		t.Fatalf("%s is required when TEST_REAL_KNOWLEDGE=1", name)
	}
	return value
}

func smokeSourceID(sourceID string, actorID uuid.UUID) string {
	value := strings.TrimSpace(sourceID) + "-smoke-" + actorID.String()[:8]
	if len([]rune(value)) <= 128 {
		return value
	}
	return "smoke-" + actorID.String()
}
