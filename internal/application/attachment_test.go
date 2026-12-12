package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	. "github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/attachment"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
)

func TestDiagnosticAttachmentUploadProcessingACLAndIdempotentReplay(t *testing.T) {
	ctx := context.Background()
	clock := fixedClock{now: time.Date(2026, 8, 24, 0, 0, 0, 0, time.UTC)}
	service, store, owner := newTestService(t, fixedAgent{result: handoffTestResult()})
	objects := memory.NewObjectStore()
	attachmentService, err := NewAttachmentService(AttachmentServiceOptions{
		Store: store, Objects: objects, Authorizer: service, Clock: clock, IDs: &incrementingIDs{next: 40}, MaxBytes: 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	service.SetAttachmentStore(store)
	device, err := service.CreateDevice(ctx, CreateDeviceCommand{Actor: owner, Brand: "Creality", Model: "Ender-3 V2"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(ctx, CreateDiagnosticSessionCommand{Actor: owner, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}

	content := []byte("[printer]\nmax_temp: 280\n")
	command := UploadAttachmentCommand{
		Actor: owner, SessionID: &session.ID, FileName: "../../printer.cfg", MediaType: "text/x-config", Content: content, IdempotencyKey: "attachment-upload-key-01",
	}
	registered, err := attachmentService.Upload(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	if !registered.Created || registered.Attachment.Status != attachment.StatusUploaded || registered.Task.Kind != DiagnosticAttachmentProcessTaskKind {
		t.Fatalf("registered attachment = %#v", registered)
	}
	if registered.Attachment.FileName != "printer.cfg" || registered.Attachment.SizeBytes != int64(len(content)) {
		t.Fatalf("sanitized attachment metadata = %#v", registered.Attachment)
	}
	if err := attachmentService.Process(ctx, ProcessAttachmentArgs{AttachmentID: registered.Attachment.ID, TaskVersion: DiagnosticAttachmentProcessTaskVersion}); err != nil {
		t.Fatal(err)
	}
	ready, err := attachmentService.Get(ctx, owner, registered.Attachment.ID)
	if err != nil || ready.Status != attachment.StatusReady {
		t.Fatalf("ready attachment = %#v, %v", ready, err)
	}
	if err := attachmentService.ValidateDiagnosticReferences(ctx, owner, session.ID, []uuid.UUID{ready.ID}); err != nil {
		t.Fatalf("ready reference rejected: %v", err)
	}
	download, err := attachmentService.Download(ctx, owner, ready.ID)
	if err != nil || download.URL == "" || !download.ExpiresAt.After(clock.now) {
		t.Fatalf("download = %#v, %v", download, err)
	}

	replayed, err := attachmentService.Upload(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	if replayed.Created || replayed.Attachment.ID != registered.Attachment.ID || replayed.Task.ID != registered.Task.ID {
		t.Fatalf("idempotent replay = %#v", replayed)
	}

	other := identity.User{ID: uuid.New(), Email: "other@example.com", DisplayName: "Other", Role: identity.RoleCustomer}
	if _, err := attachmentService.Get(ctx, other, ready.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("other user attachment access = %v", err)
	}
	if _, err := attachmentService.Upload(ctx, UploadAttachmentCommand{Actor: owner, SessionID: &session.ID, FileName: "bad.pdf", MediaType: "application/pdf", Content: []byte("not allowed"), IdempotencyKey: "attachment-upload-key-02"}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("unsupported media type error = %v", err)
	}
	if _, err := attachmentService.Upload(ctx, UploadAttachmentCommand{Actor: owner, SessionID: &session.ID, FileName: "large.txt", MediaType: "text/plain", Content: make([]byte, 1025), IdempotencyKey: "attachment-upload-key-03"}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("oversize error = %v", err)
	}
	if err := attachmentService.ValidateDiagnosticReferences(ctx, owner, session.ID, []uuid.UUID{uuid.New()}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown reference error = %v", err)
	}

	missingReader := &missingAttachmentReader{base: objects}
	failedService, err := NewAttachmentService(AttachmentServiceOptions{Store: store, Objects: missingReader, Authorizer: service, Clock: clock, IDs: &incrementingIDs{next: 80}, MaxBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	missing, err := attachmentService.Upload(ctx, UploadAttachmentCommand{Actor: owner, SessionID: &session.ID, FileName: "missing.log", MediaType: "text/x-log", Content: []byte("will disappear"), IdempotencyKey: "attachment-upload-key-04"})
	if err != nil {
		t.Fatal(err)
	}
	if err := failedService.Process(ctx, ProcessAttachmentArgs{AttachmentID: missing.Attachment.ID, TaskVersion: DiagnosticAttachmentProcessTaskVersion}); err == nil {
		t.Fatal("missing object unexpectedly processed")
	}
	failed, err := attachmentService.Get(ctx, owner, missing.Attachment.ID)
	if err != nil || failed.Status != attachment.StatusFailed || failed.FailureReason != "object_read_failed" {
		t.Fatalf("failed attachment = %#v, %v", failed, err)
	}
}

type missingAttachmentReader struct{ base *memory.ObjectStore }

func (s *missingAttachmentReader) Put(ctx context.Context, key, mediaType string, content []byte) (StoredObject, error) {
	return s.base.Put(ctx, key, mediaType, content)
}

func (s *missingAttachmentReader) PresignGet(ctx context.Context, key string, expiry time.Duration) (string, error) {
	return s.base.PresignGet(ctx, key, expiry)
}

func (s *missingAttachmentReader) ReadContent(context.Context, string, int64) ([]byte, error) {
	return nil, errors.New("object missing")
}

func TestDiagnosticAttachmentUploadRemovesFreshObjectWhenRegistrationFails(t *testing.T) {
	ctx := context.Background()
	clock := fixedClock{now: time.Date(2026, 8, 24, 0, 0, 0, 0, time.UTC)}
	service, store, owner := newTestService(t, fixedAgent{result: handoffTestResult()})
	objects := &trackingAttachmentObjectStore{ObjectStore: memory.NewObjectStore()}
	failingStore := failingAttachmentStore{AttachmentStore: store, err: errors.New("transaction aborted")}
	attachmentService, err := NewAttachmentService(AttachmentServiceOptions{
		Store: failingStore, Objects: objects, Authorizer: service, Clock: clock, IDs: &incrementingIDs{next: 120}, MaxBytes: 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	device, err := service.CreateDevice(ctx, CreateDeviceCommand{Actor: owner, Brand: "Creality", Model: "Ender-3 V2"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(ctx, CreateDiagnosticSessionCommand{Actor: owner, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	_, err = attachmentService.Upload(ctx, UploadAttachmentCommand{
		Actor: owner, SessionID: &session.ID, FileName: "retry.log", MediaType: "text/x-log", Content: []byte("sample"), IdempotencyKey: "attachment-upload-cleanup-01",
	})
	if !errors.Is(err, failingStore.err) {
		t.Fatalf("Upload error = %v", err)
	}
	if objects.lastKey == "" {
		t.Fatal("test object store did not receive Put")
	}
	if _, ok := objects.Read(objects.lastKey); ok {
		t.Fatalf("fresh object %q remained after failed registration", objects.lastKey)
	}
}

func TestWorkOrderAttachmentAuthorizationUsesSingleObjectACL(t *testing.T) {
	ctx := context.Background()
	service, store, owner := newTestService(t, fixedAgent{
		result: diagnosis.Result{
			Summary: "固定资料建议人工确认", Evidence: []string{"固定引用"}, Steps: []string{"核对设备状态"}, Risks: []string{"存在现场风险"}, Uncertainty: []string{"需要确认"},
			Citations: []diagnosis.Citation{{DocumentID: uuid.New(), RevisionID: uuid.New(), Title: "固定资料", Section: "Safety", SourceURL: "https://example.test/safety", Excerpt: "固定引用"}},
		},
		draft: &DraftCandidate{Description: "请人工复核固定资料", SuggestedPriority: workorder.PriorityNormal},
	})
	objects := memory.NewObjectStore()
	attachments, err := NewAttachmentService(AttachmentServiceOptions{Store: store, Objects: objects, Authorizer: service, Clock: fixedClock{now: time.Date(2026, 8, 24, 0, 0, 0, 0, time.UTC)}, IDs: &incrementingIDs{next: 160}, MaxBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	device, err := service.CreateDevice(ctx, CreateDeviceCommand{Actor: owner, Brand: "Creality", Model: "Ender-3 V2"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(ctx, CreateDiagnosticSessionCommand{Actor: owner, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.SendDiagnosticMessage(ctx, SendDiagnosticMessageCommand{Actor: owner, SessionID: session.ID, Content: "需要人工确认", IdempotencyKey: "work-order-attachment-draft-01"})
	if err != nil || result.WorkOrderDraft == nil {
		t.Fatalf("draft diagnostic result = %#v, %v", result, err)
	}
	workOrderID := result.WorkOrderDraft.DraftID
	if _, err := attachments.Upload(ctx, UploadAttachmentCommand{Actor: owner, WorkOrderID: &workOrderID, FileName: "printer.log", MediaType: "text/x-log", Content: []byte("sample"), IdempotencyKey: "work-order-attachment-upload-01"}); err != nil {
		t.Fatalf("owner work-order upload error = %v", err)
	}
	foreign := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
	if _, err := attachments.ListWorkOrder(ctx, foreign, workOrderID, AttachmentListQuery{Limit: 10}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign work-order attachment list error = %v", err)
	}
	if _, err := attachments.Upload(ctx, UploadAttachmentCommand{Actor: foreign, WorkOrderID: &workOrderID, FileName: "foreign.log", MediaType: "text/x-log", Content: []byte("sample"), IdempotencyKey: "work-order-attachment-upload-02"}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("foreign work-order attachment upload error = %v", err)
	}
}

type trackingAttachmentObjectStore struct {
	*memory.ObjectStore
	lastKey string
}

func (s *trackingAttachmentObjectStore) Put(ctx context.Context, key, mediaType string, content []byte) (StoredObject, error) {
	s.lastKey = key
	return s.ObjectStore.Put(ctx, key, mediaType, content)
}

type failingAttachmentStore struct {
	AttachmentStore
	err error
}

func (s failingAttachmentStore) RegisterAttachmentAndEnqueue(context.Context, attachment.Attachment, audit.Entry, ProcessAttachmentArgs, string, string) (AttachmentRegistrationOutcome, error) {
	return AttachmentRegistrationOutcome{}, errors.Join(ErrAttachmentRegistrationAborted, s.err)
}
