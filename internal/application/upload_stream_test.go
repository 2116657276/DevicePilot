package application_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	. "github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/attachment"
	"github.com/2116657276/DevicePilot/internal/platform"
)

type interruptedUpload struct{}

func (interruptedUpload) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestStageUploadBoundAndAbort(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	src := bytes.NewReader(make([]byte, 2<<20))
	var limit *UploadLimitError
	if _, err := StageUpload(src, 1<<20); !errors.As(err, &limit) || src.Len() != (1<<20)-1 {
		t.Fatalf("limit: remaining=%d err=%v", src.Len(), err)
	}
	if _, err := StageUpload(io.MultiReader(src, interruptedUpload{}), 1<<20); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("disconnect: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("unreleased files: %v %v", entries, err)
	}
}

type chunkedObjects struct{ *memory.ObjectStore }

func (s chunkedObjects) ReadInto(ctx context.Context, key string, max int64, dst io.Writer) error {
	data, err := s.ReadContent(ctx, key, max)
	if err != nil {
		return err
	}
	for i := range data {
		if _, err := dst.Write(data[i : i+1]); err != nil {
			return err
		}
	}
	return nil
}

func TestStagedAttachmentStreamValidation(t *testing.T) {
	ctx := t.Context()
	service, store, owner := newTestService(t, fixedAgent{result: handoffTestResult()})
	dev, err := service.CreateDevice(ctx, CreateDeviceCommand{Actor: owner, Brand: "Voron", Model: "V2.4"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(ctx, CreateDiagnosticSessionCommand{Actor: owner, DeviceID: dev.ID})
	if err != nil {
		t.Fatal(err)
	}
	objects := chunkedObjects{memory.NewObjectStore()}
	svc, err := NewAttachmentService(AttachmentServiceOptions{Store: store, Objects: objects, Authorizer: service, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, MaxBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"valid": "中文🙂\n", "truncated": "a\xe4\xb8", "invalid": "a\xff"} {
		t.Run(name, func(t *testing.T) {
			staged, err := StageUpload(bytes.NewBufferString(content), 1024)
			if err != nil {
				t.Fatal(err)
			}
			defer staged.Close()
			cmd := UploadAttachmentCommand{Actor: owner, SessionID: &session.ID, FileName: "fixture.log", MediaType: "text/x-log", Staged: staged, IdempotencyKey: "stage-attachment-" + name}
			reg, err := svc.Upload(ctx, cmd)
			if err != nil {
				t.Fatal(err)
			}
			replay, err := svc.Upload(ctx, cmd)
			if err != nil || replay.Created || replay.Attachment.ID != reg.Attachment.ID || replay.Task.ID != reg.Task.ID {
				t.Fatalf("replay: %v", err)
			}
			err = svc.Process(ctx, ProcessAttachmentArgs{AttachmentID: reg.Attachment.ID, TaskVersion: DiagnosticAttachmentProcessTaskVersion})
			a, getErr := svc.Get(ctx, owner, reg.Attachment.ID)
			if getErr != nil {
				t.Fatal(getErr)
			}
			if name == "valid" {
				if err != nil || a.Status != attachment.StatusReady {
					t.Fatalf("split valid UTF-8: %v %v", err, a.Status)
				}
			} else if !errors.Is(err, domain.ErrConflict) || a.Status != attachment.StatusFailed || a.FailureReason != "content_validation_failed" {
				t.Fatalf("invalid UTF-8: %v %+v", err, a)
			}
		})
	}
}
