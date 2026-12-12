package application_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	. "github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/attachment"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
)

func TestAttachmentReplayAfterLostCommitReceipt(t *testing.T) {
	ctx := context.Background()
	service, store, owner := newTestService(t, fixedAgent{result: handoffTestResult()})
	device, err := service.CreateDevice(ctx, CreateDeviceCommand{Actor: owner, Brand: "Creality", Model: "Ender-3 V2"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(ctx, CreateDiagnosticSessionCommand{Actor: owner, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}

	objects := memory.NewObjectStore()
	registrations := &lostAttachmentReceiptStore{AttachmentStore: store}
	attachments, err := NewAttachmentService(AttachmentServiceOptions{
		Store: registrations, Objects: objects, Authorizer: service,
		Clock: fixedClock{now: time.Date(2026, 8, 24, 0, 0, 0, 0, time.UTC)},
		IDs:   &incrementingIDs{next: 120}, MaxBytes: 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	command := UploadAttachmentCommand{
		Actor: owner, SessionID: &session.ID, FileName: "retry.log", MediaType: "text/x-log",
		Content: []byte("synthetic log"), IdempotencyKey: "attachment-lost-receipt",
	}
	// The caller loses the first response. A successful server-side reconciliation
	// is also acceptable, provided that replay preserves the same registration.
	_, _ = attachments.Upload(ctx, command)
	committed := registrations.committed
	if !committed.Created || committed.Task.Kind != DiagnosticAttachmentProcessTaskKind {
		t.Fatalf("fixture did not commit attachment and task: %+v", committed.Task)
	}
	replay, err := attachments.Upload(ctx, command)
	if err != nil {
		t.Fatalf("replay failed: %v", err)
	}
	if replay.Created || replay.Attachment.ID != committed.Attachment.ID || replay.Task.ID != committed.Task.ID {
		t.Fatalf("replay did not return the original attachment and task")
	}
	content, exists := objects.Read(replay.Attachment.ObjectKey)
	t.Logf("attachment=%s task=%v object_exists=%t", replay.Attachment.ID, replay.Task.ID, exists)
	if !exists || !bytes.Equal(content, command.Content) {
		t.Fatal("replayed attachment must reference the original readable bytes")
	}
	if err := objects.Delete(ctx, replay.Attachment.ObjectKey); err != nil {
		t.Fatal(err)
	}
	if _, err := attachments.Upload(ctx, command); !errors.Is(err, domain.ErrDependency) {
		t.Fatalf("a historical missing object must not be replayed as available: %v", err)
	}
}

type lostAttachmentReceiptStore struct {
	AttachmentStore
	committed AttachmentRegistrationOutcome
}

func (s *lostAttachmentReceiptStore) RegisterAttachmentAndEnqueue(ctx context.Context, value attachment.Attachment, entry audit.Entry, args ProcessAttachmentArgs, key, hash string) (AttachmentRegistrationOutcome, error) {
	result, err := s.AttachmentStore.RegisterAttachmentAndEnqueue(ctx, value, entry, args, key, hash)
	if err == nil && result.Created && !s.committed.Created {
		s.committed = result
		return AttachmentRegistrationOutcome{}, errors.New("commit receipt lost after successful registration")
	}
	return result, err
}
