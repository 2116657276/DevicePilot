package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	miniosdk "github.com/minio/minio-go/v7"

	minioadapter "github.com/2116657276/DevicePilot/internal/adapters/minio"
	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	riveradapter "github.com/2116657276/DevicePilot/internal/adapters/river"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/attachment"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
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
	newService := func(t *testing.T, registrations application.AttachmentStore, objects application.ObjectStore) *application.AttachmentService {
		t.Helper()
		attachmentService, err := application.NewAttachmentService(application.AttachmentServiceOptions{
			Store: registrations, Objects: objects, Authorizer: store,
			Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, MaxBytes: 10 << 20,
		})
		if err != nil {
			t.Fatal(err)
		}
		return attachmentService
	}
	prefix := "diagnostic-attachments/" + actor.ID.String() + "/"
	t.Run("lost commit receipt with unavailable lookup", func(t *testing.T) {
		fault := &attachmentReceiptFault{AttachmentStore: attachmentStore}
		objects := &countedAttachmentObjects{Store: objectStore}
		client := newService(t, fault, objects)
		command := command
		command.IdempotencyKey += "-lost-receipt"
		before := countMinIOObjects(t, ctx, storageClient, minioBucket, prefix)
		if _, err := client.Upload(ctx, command); !errors.Is(err, domain.ErrDependency) {
			t.Fatalf("ambiguous response must be retryable: %v", err)
		}
		if !fault.committed.Created {
			t.Fatal("fixture did not commit")
		}
		// A new service can recover the same result after the first process exits.
		retry := newService(t, attachmentStore, objects)
		replayed, err := retry.Upload(ctx, command)
		if err != nil || replayed.Created || replayed.Attachment.ID != fault.committed.Attachment.ID || replayed.Task.ID != fault.committed.Task.ID {
			t.Fatalf("replay failed to recover committed registration: %v", err)
		}
		download, err := retry.Download(ctx, actor, replayed.Attachment.ID)
		if err != nil {
			t.Fatal(err)
		}
		requireDownloadedAttachment(t, ctx, download.URL, command.Content, replayed.Attachment.SHA256)
		if puts := objects.puts.Load(); puts != 1 {
			t.Fatalf("upload and retry performed %d PUTs", puts)
		}
		growth := countMinIOObjects(t, ctx, storageClient, minioBucket, prefix) - before
		if growth != 1 {
			t.Fatalf("object growth = %d", growth)
		}
		assertAttachmentRegistrationCounts(t, ctx, store, actor.ID, replayed.Attachment.ID, command.IdempotencyKey)
		conflicting := command
		conflicting.Content = []byte("different bytes")
		if _, err := retry.Upload(ctx, conflicting); !errors.Is(err, domain.ErrIdempotencyConflict) || objects.puts.Load() != 1 {
			t.Fatalf("conflicting replay must fail before PUT: %v", err)
		}
		t.Logf("retry returned the original task and SHA-256; PUTs=%d net_objects=%d", objects.puts.Load(), growth)
	})

	t.Run("definite rollback removes object and rolls back River", func(t *testing.T) {
		inserter := &rollbackAttachmentTaskInserter{AttachmentTaskInserter: queue}
		objects := &countedAttachmentObjects{Store: objectStore}
		client := newService(t, store.WithAttachmentTaskInserter(inserter), objects)
		command := command
		command.IdempotencyKey += "-definite-rollback"
		before := countMinIOObjects(t, ctx, storageClient, minioBucket, prefix)
		if _, err := client.Upload(ctx, command); !errors.Is(err, application.ErrAttachmentRegistrationAborted) {
			t.Fatalf("expected proven rollback: %v", err)
		}
		if inserter.attachmentID == uuid.Nil || objects.puts.Load() != 1 {
			t.Fatal("fixture did not PUT and reach River insertion")
		}
		var count int
		err := store.Pool.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM diagnostic_attachments WHERE id = $1) +
			(SELECT count(*) FROM river_job WHERE kind = $2 AND args->>'attachment_id' = $3) +
			(SELECT count(*) FROM audit_logs WHERE object_id = $1) +
			(SELECT count(*) FROM idempotency_records WHERE actor_id = $4 AND idempotency_key = $5) +
			(SELECT count(*) FROM diagnostic_attachment_uploads WHERE object_key LIKE $6)`,
			inserter.attachmentID, application.DiagnosticAttachmentProcessTaskKind, inserter.attachmentID.String(), actor.ID, command.IdempotencyKey, prefix+"%").Scan(&count)
		if err != nil || count != 0 || countMinIOObjects(t, ctx, storageClient, minioBucket, prefix) != before {
			t.Fatalf("rollback leaked state: database rows=%d err=%v", count, err)
		}
		t.Log("PUTs=1; object growth=0; attachment, job, audit, idempotency and upload records=0")
	})

	t.Run("expired process exit and cleanup retry", func(t *testing.T) {
		before := countMinIOObjects(t, ctx, storageClient, minioBucket, prefix)
		abandonedKey := prefix + uuid.NewString() + "/abandoned"
		liveKey := prefix + uuid.NewString() + "/live"
		for _, key := range []string{abandonedKey, liveKey} {
			if err := store.ReserveAttachmentUpload(ctx, key); err != nil {
				t.Fatal(err)
			}
			if _, err := objectStore.Put(ctx, key, "text/plain", content); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = objectStore.Delete(context.Background(), key)
				_, _ = store.Pool.Exec(context.Background(), "DELETE FROM diagnostic_attachment_uploads WHERE object_key = $1", key)
			})
		}
		expire := func(key string) {
			t.Helper()
			if _, err := store.Pool.Exec(ctx, `UPDATE diagnostic_attachment_uploads
				SET expires_at = statement_timestamp() - interval '2 minutes', cleanup_after = statement_timestamp() - interval '1 minute'
				WHERE object_key = $1`, key); err != nil {
				t.Fatal(err)
			}
		}
		expire(abandonedKey)
		// Simulate a stale reservation for a referenced object. Both the
		// candidate query and the retirement write must protect this key.
		if err := store.ReserveAttachmentUpload(ctx, registered.Attachment.ObjectKey); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = store.Pool.Exec(context.Background(), "DELETE FROM diagnostic_attachment_uploads WHERE object_key = $1", registered.Attachment.ObjectKey)
		})
		expire(registered.Attachment.ObjectKey)
		if retired, err := store.RetireAttachmentUpload(ctx, registered.Attachment.ObjectKey); err != nil || retired {
			t.Fatalf("referenced object may not be retired: %v", err)
		}
		objects := &countedAttachmentObjects{Store: objectStore, failDeleteOnce: true}
		restarted := newService(t, attachmentStore, objects)
		if err := restarted.SweepAttachmentUploads(ctx); err == nil {
			t.Fatal("expected injected object deletion failure")
		}
		if countMinIOObjects(t, ctx, storageClient, minioBucket, prefix) != before+2 {
			t.Fatal("first sweep removed a protected object")
		}
		var retired bool
		if err := store.Pool.QueryRow(ctx, "SELECT retired FROM diagnostic_attachment_uploads WHERE object_key = $1", abandonedKey).Scan(&retired); err != nil || !retired {
			t.Fatalf("failed cleanup must retain a retired reservation: %v", err)
		}
		late := registered.Attachment
		late.ID, late.ObjectKey, late.TaskID = uuid.New(), abandonedKey, nil
		args, err := application.NewProcessAttachmentArgs(late.ID)
		if err != nil {
			t.Fatal(err)
		}
		entry := audit.Entry{ID: uuid.New(), ActorID: actor.ID, ActorRole: actor.Role, ObjectType: "diagnostic_attachment", ObjectID: late.ID, Action: "upload", DataVersion: "v1", CreatedAt: now}
		if _, err := attachmentStore.RegisterAttachmentAndEnqueue(ctx, late, entry, args, "late-abandoned-attempt", strings.Repeat("a", 64)); !errors.Is(err, domain.ErrDependency) {
			t.Fatalf("retired upload reached registration: %v", err)
		}
		expire(abandonedKey)
		if err := restarted.SweepAttachmentUploads(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := objectStore.StatAttachment(ctx, liveKey); err != nil {
			t.Fatalf("sweep removed a live upload: %v", err)
		}
		if _, err := objectStore.StatAttachment(ctx, registered.Attachment.ObjectKey); err != nil {
			t.Fatalf("sweep removed a referenced object: %v", err)
		}
		if countMinIOObjects(t, ctx, storageClient, minioBucket, prefix) != before+1 {
			t.Fatal("expired orphan did not converge after retry")
		}
		t.Log("expired orphan removed after deletion retry; live and registered objects still present")
	})

	t.Run("20 concurrent identical uploads", func(t *testing.T) {
		objects := &countedAttachmentObjects{Store: objectStore}
		client := newService(t, attachmentStore, objects)
		command := command
		command.IdempotencyKey += "-concurrent"
		const concurrent = 20
		before := countMinIOObjects(t, ctx, storageClient, minioBucket, prefix)
		type result struct {
			outcome application.AttachmentRegistrationOutcome
			err     error
		}
		ready := make(chan struct{})
		results := make(chan result, concurrent)
		for range concurrent {
			go func() {
				<-ready
				outcome, err := client.Upload(ctx, command)
				results <- result{outcome, err}
			}()
		}
		close(ready)
		var id uuid.UUID
		var task int64
		var created int
		for range concurrent {
			result := <-results
			if result.err != nil {
				t.Errorf("concurrent retry: %v", result.err)
				continue
			}
			if id == uuid.Nil {
				id, task = result.outcome.Attachment.ID, result.outcome.Task.ID
			}
			if result.outcome.Attachment.ID != id || result.outcome.Task.ID != task {
				t.Error("concurrent uploads returned different registrations")
			}
			if result.outcome.Created {
				created++
			}
		}
		growth := countMinIOObjects(t, ctx, storageClient, minioBucket, prefix) - before
		if created != 1 || growth != 1 {
			t.Fatalf("expected one registration and object; created=%d net_objects=%d", created, growth)
		}
		assertAttachmentRegistrationCounts(t, ctx, store, actor.ID, id, command.IdempotencyKey)
		t.Logf("requests=%d PUTs=%d net_objects=%d", concurrent, objects.puts.Load(), growth)
	})

}

type attachmentReceiptFault struct {
	application.AttachmentStore
	committed application.AttachmentRegistrationOutcome
}

func (s *attachmentReceiptFault) RegisterAttachmentAndEnqueue(ctx context.Context, value attachment.Attachment, entry audit.Entry, args application.ProcessAttachmentArgs, key, hash string) (application.AttachmentRegistrationOutcome, error) {
	result, err := s.AttachmentStore.RegisterAttachmentAndEnqueue(ctx, value, entry, args, key, hash)
	if err == nil && result.Created {
		s.committed = result
		return application.AttachmentRegistrationOutcome{}, errors.New("simulated lost commit receipt")
	}
	return result, err
}

func (s *attachmentReceiptFault) FindAttachmentRegistration(ctx context.Context, owner uuid.UUID, key, hash string) (application.AttachmentRegistrationOutcome, error) {
	if s.committed.Created {
		return application.AttachmentRegistrationOutcome{}, domain.ErrDependency
	}
	return s.AttachmentStore.FindAttachmentRegistration(ctx, owner, key, hash)
}

type rollbackAttachmentTaskInserter struct {
	postgres.AttachmentTaskInserter
	attachmentID uuid.UUID
}

func (s *rollbackAttachmentTaskInserter) EnqueueAttachmentProcessTx(ctx context.Context, tx pgx.Tx, args application.ProcessAttachmentArgs) (application.EnqueuedTask, error) {
	if _, err := s.AttachmentTaskInserter.EnqueueAttachmentProcessTx(ctx, tx, args); err != nil {
		return application.EnqueuedTask{}, err
	}
	s.attachmentID = args.AttachmentID
	return application.EnqueuedTask{}, errors.New("injected failure before commit")
}

type countedAttachmentObjects struct {
	*minioadapter.Store
	puts           atomic.Int64
	failDeleteOnce bool
}

func (s *countedAttachmentObjects) Put(ctx context.Context, key, contentType string, content []byte) (application.StoredObject, error) {
	s.puts.Add(1)
	return s.Store.Put(ctx, key, contentType, content)
}

func (s *countedAttachmentObjects) Delete(ctx context.Context, key string) error {
	if s.failDeleteOnce {
		s.failDeleteOnce = false
		return errors.New("injected object deletion failure")
	}
	return s.Store.Delete(ctx, key)
}

func requireDownloadedAttachment(t *testing.T, ctx context.Context, address string, want []byte, digest string) {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		t.Fatal("invalid presigned download URL")
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal("could not download original object")
	}
	defer response.Body.Close()
	got, err := io.ReadAll(io.LimitReader(response.Body, int64(len(want))+1))
	if err != nil || response.StatusCode != http.StatusOK || !bytes.Equal(got, want) || fmt.Sprintf("%x", sha256.Sum256(got)) != digest {
		t.Fatalf("download did not return the original bytes and digest: status=%d", response.StatusCode)
	}
}

func assertAttachmentRegistrationCounts(t *testing.T, ctx context.Context, store *postgres.Store, actorID, attachmentID uuid.UUID, key string) {
	t.Helper()
	var attachments, tasks, audits, records int
	err := store.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM diagnostic_attachments WHERE id = $1),
		(SELECT count(*) FROM river_job WHERE kind = $2 AND args->>'attachment_id' = $3),
		(SELECT count(*) FROM audit_logs WHERE object_id = $1 AND actor_id = $4 AND action = 'upload'),
		(SELECT count(*) FROM idempotency_records WHERE actor_id = $4 AND idempotency_key = $5)`,
		attachmentID, application.DiagnosticAttachmentProcessTaskKind, attachmentID.String(), actorID, key).Scan(&attachments, &tasks, &audits, &records)
	if err != nil || attachments != 1 || tasks != 1 || audits != 1 || records != 1 {
		t.Fatalf("registration rows: attachment=%d task=%d audit=%d idempotency=%d err=%v", attachments, tasks, audits, records, err)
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
