package integration_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	miniosdk "github.com/minio/minio-go/v7"

	minioadapter "github.com/2116657276/DevicePilot/internal/adapters/minio"
	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	riveradapter "github.com/2116657276/DevicePilot/internal/adapters/river"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/attachment"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/platform"
)

// This test is deliberately opt-in. It covers the real PostgreSQL, River and
// MinIO attachment path without starting an Agent, Python service or worker.
// The regular unit and contract gates remain deterministic and do not write to
// a developer database unless this flag is set explicitly.
func TestRealDiagnosticAttachmentPostgresMinIO(t *testing.T) {
	if os.Getenv("TEST_REAL_ATTACHMENTS") != "1" {
		t.Skip("TEST_REAL_ATTACHMENTS=1 is required")
	}
	databaseURL := requiredAttachmentEnv(t, "TEST_DATABASE_URL")
	minioEndpoint := requiredAttachmentEnv(t, "TEST_MINIO_ENDPOINT")
	minioAccessKey := requiredAttachmentEnv(t, "TEST_MINIO_ACCESS_KEY")
	minioSecretKey := requiredAttachmentEnv(t, "TEST_MINIO_SECRET_KEY")
	minioBucket := requiredAttachmentEnv(t, "TEST_MINIO_BUCKET")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	storageClient := newMinIOClient(t, minioEndpoint, minioAccessKey, minioSecretKey)
	ensureAttachmentBucket(t, ctx, storageClient, minioBucket)

	store, err := postgres.New(ctx, databaseURL, 4, 0)
	if err != nil {
		t.Fatalf("connect PostgreSQL: %v", err)
	}
	t.Cleanup(store.Close)

	queue, err := riveradapter.New(riveradapter.Options{
		Pool:        store.Pool,
		Handler:     application.UnavailableKnowledgeRevisionHandler{},
		MaxWorkers:  1,
		MaxAttempts: 2,
		AttachmentHandler: application.AttachmentJobHandlerFunc(func(context.Context, application.ProcessAttachmentArgs) error {
			return nil
		}),
	})
	if err != nil {
		t.Fatalf("build River client: %v", err)
	}
	attachmentStore := store.WithAttachmentTaskInserter(queue)
	objectStore, err := minioadapter.New(minioEndpoint, minioAccessKey, minioSecretKey, minioBucket, false)
	if err != nil {
		t.Fatalf("build MinIO adapter: %v", err)
	}
	service, err := application.NewAttachmentService(application.AttachmentServiceOptions{
		Store:      attachmentStore,
		Objects:    objectStore,
		Authorizer: store,
		Clock:      platform.RealClock{},
		IDs:        platform.RandomIDs{},
		MaxBytes:   10 << 20,
	})
	if err != nil {
		t.Fatalf("build attachment service: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	actorID, deviceID, sessionID := uuid.New(), uuid.New(), uuid.New()
	actor := identity.User{ID: actorID, Email: "attachment-" + actorID.String() + "@example.test", DisplayName: "Attachment Integration", Role: identity.RoleCustomer, CreatedAt: now}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at) VALUES ($1, $2, $3, $4, $5, $6)`, actor.ID, actor.Email, "integration", actor.DisplayName, actor.Role, actor.CreatedAt); err != nil {
		t.Fatalf("create integration actor: %v", err)
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO devices (id, owner_id, brand, model, serial_number, notes, created_at) VALUES ($1, $2, 'Creality', 'Ender-3 S1', $3, '', $4)`, deviceID, actor.ID, "attachment-"+actorID.String(), now); err != nil {
		t.Fatalf("create integration device: %v", err)
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO diagnostic_sessions (id, device_id, owner_id, status, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6)`, sessionID, deviceID, actor.ID, diagnosis.SessionActive, now, now); err != nil {
		t.Fatalf("create integration session: %v", err)
	}
	t.Cleanup(func() {
		cleanupRealAttachment(t, context.Background(), store, storageClient, minioBucket, actorID, deviceID, sessionID)
	})

	content := []byte("M115\nFIRMWARE_NAME:Marlin 2.1.2.7\n")
	command := application.UploadAttachmentCommand{
		Actor: actor, SessionID: &sessionID, FileName: "../../printer.log", MediaType: "text/x-log", Content: content, IdempotencyKey: "real-attachment-upload-0001",
	}
	registered, err := service.Upload(ctx, command)
	if err != nil {
		t.Fatalf("upload attachment: %v", err)
	}
	if !registered.Created || registered.Attachment.Status != attachment.StatusUploaded || registered.Task.ID == 0 || registered.Task.Kind != application.DiagnosticAttachmentProcessTaskKind {
		t.Fatalf("registered attachment = %#v", registered)
	}
	if registered.Attachment.FileName != "printer.log" || registered.Attachment.SizeBytes != int64(len(content)) {
		t.Fatalf("sanitized attachment metadata = %#v", registered.Attachment)
	}

	replayed, err := service.Upload(ctx, command)
	if err != nil {
		t.Fatalf("replay attachment upload: %v", err)
	}
	if replayed.Created || replayed.Attachment.ID != registered.Attachment.ID || replayed.Task.ID != registered.Task.ID {
		t.Fatalf("idempotent replay = %#v", replayed)
	}
	var attachmentCount, idempotencyCount, auditCount, taskCount, objectCount int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM diagnostic_attachments WHERE session_id = $1`, sessionID).Scan(&attachmentCount); err != nil {
		t.Fatalf("count attachments: %v", err)
	}
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM idempotency_records WHERE actor_id = $1 AND action = 'diagnostic_attachment_upload' AND idempotency_key = $2`, actor.ID, command.IdempotencyKey).Scan(&idempotencyCount); err != nil {
		t.Fatalf("count attachment idempotency records: %v", err)
	}
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM audit_logs WHERE actor_id = $1 AND object_type = 'diagnostic_attachment' AND object_id = $2 AND action = 'upload'`, actor.ID, registered.Attachment.ID).Scan(&auditCount); err != nil {
		t.Fatalf("count attachment audit records: %v", err)
	}
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind = $1 AND args->>'attachment_id' = $2`, application.DiagnosticAttachmentProcessTaskKind, registered.Attachment.ID.String()).Scan(&taskCount); err != nil {
		t.Fatalf("count attachment tasks: %v", err)
	}
	objectCount = countMinIOObjects(t, ctx, storageClient, minioBucket, "diagnostic-attachments/"+actor.ID.String()+"/")
	if attachmentCount != 1 || idempotencyCount != 1 || auditCount != 1 || taskCount != 1 || objectCount != 1 {
		t.Fatalf("registration counts = attachments %d idempotency %d audits %d tasks %d objects %d", attachmentCount, idempotencyCount, auditCount, taskCount, objectCount)
	}

	if err := service.Process(ctx, application.ProcessAttachmentArgs{AttachmentID: registered.Attachment.ID, TaskVersion: application.DiagnosticAttachmentProcessTaskVersion}); err != nil {
		t.Fatalf("process attachment: %v", err)
	}
	ready, err := service.Get(ctx, actor, registered.Attachment.ID)
	if err != nil || ready.Status != attachment.StatusReady || ready.ProcessedAt == nil {
		t.Fatalf("ready attachment = %#v, %v", ready, err)
	}
	if err := service.ValidateDiagnosticReferences(ctx, actor, sessionID, []uuid.UUID{ready.ID}); err != nil {
		t.Fatalf("ready reference rejected: %v", err)
	}
	page, err := service.ListSession(ctx, actor, sessionID, application.AttachmentListQuery{Limit: 10})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != ready.ID {
		t.Fatalf("attachment list = %#v, %v", page, err)
	}
	download, err := service.Download(ctx, actor, ready.ID)
	if err != nil || download.URL == "" || !download.ExpiresAt.After(time.Now().UTC()) {
		t.Fatalf("attachment download = %#v, %v", download, err)
	}

	other := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
	if _, err := service.Get(ctx, other, ready.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign attachment access = %v", err)
	}
	if _, err := service.ListSession(ctx, other, sessionID, application.AttachmentListQuery{Limit: 10}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign attachment list = %v", err)
	}
}

func requiredAttachmentEnv(t *testing.T, name string) string {
	t.Helper()
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		t.Fatalf("%s is required when TEST_REAL_ATTACHMENTS=1", name)
	}
	return value
}

func ensureAttachmentBucket(t *testing.T, ctx context.Context, client *miniosdk.Client, bucket string) {
	t.Helper()
	exists, err := client.BucketExists(ctx, bucket)
	if err != nil {
		t.Fatalf("check MinIO attachment bucket: %v", err)
	}
	if exists {
		return
	}
	if err := client.MakeBucket(ctx, bucket, miniosdk.MakeBucketOptions{}); err != nil {
		stillExists, checkErr := client.BucketExists(ctx, bucket)
		if checkErr != nil || !stillExists {
			t.Fatalf("create MinIO attachment bucket: %v", err)
		}
	}
}

func countMinIOObjects(t *testing.T, ctx context.Context, client *miniosdk.Client, bucket, prefix string) int {
	t.Helper()
	count := 0
	for object := range client.ListObjects(ctx, bucket, miniosdk.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if object.Err != nil {
			t.Fatalf("list MinIO attachment objects: %v", object.Err)
		}
		count++
	}
	return count
}

func cleanupRealAttachment(t *testing.T, ctx context.Context, store *postgres.Store, storageClient *miniosdk.Client, bucket string, actorID, deviceID, sessionID uuid.UUID) {
	t.Helper()
	rows, err := store.Pool.Query(ctx, `SELECT object_key FROM diagnostic_attachments WHERE session_id = $1`, sessionID)
	if err == nil {
		for rows.Next() {
			var objectKey string
			if scanErr := rows.Scan(&objectKey); scanErr == nil {
				if removeErr := storageClient.RemoveObject(ctx, bucket, objectKey, miniosdk.RemoveObjectOptions{}); removeErr != nil {
					t.Errorf("remove real attachment object: %v", removeErr)
				}
			}
		}
		rows.Close()
	}
	_, _ = store.Pool.Exec(ctx, `DELETE FROM diagnostic_message_attachments WHERE attachment_id IN (SELECT id FROM diagnostic_attachments WHERE session_id = $1)`, sessionID)
	_, _ = store.Pool.Exec(ctx, `DELETE FROM river_job WHERE kind = $1 AND args->>'attachment_id' IN (SELECT id::text FROM diagnostic_attachments WHERE session_id = $2)`, application.DiagnosticAttachmentProcessTaskKind, sessionID)
	_, _ = store.Pool.Exec(ctx, `DELETE FROM idempotency_records WHERE actor_id = $1 AND action = 'diagnostic_attachment_upload'`, actorID)
	_, _ = store.Pool.Exec(ctx, `DELETE FROM audit_logs WHERE actor_id = $1 AND object_type = 'diagnostic_attachment'`, actorID)
	_, _ = store.Pool.Exec(ctx, `DELETE FROM diagnostic_attachments WHERE session_id = $1`, sessionID)
	_, _ = store.Pool.Exec(ctx, `DELETE FROM diagnostic_sessions WHERE id = $1`, sessionID)
	_, _ = store.Pool.Exec(ctx, `DELETE FROM devices WHERE id = $1`, deviceID)
	_, _ = store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, actorID)
}
