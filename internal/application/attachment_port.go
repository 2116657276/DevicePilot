package application

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain/attachment"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
)

type AttachmentCursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

type AttachmentListQuery struct {
	After *AttachmentCursor
	Limit int64
}

type AttachmentList struct {
	Items      []attachment.Attachment
	NextCursor *AttachmentCursor
}

type AttachmentRegistrationOutcome struct {
	Attachment attachment.Attachment
	Task       EnqueuedTask
	Created    bool
}

// ErrAttachmentRegistrationAborted means the attempted object cannot have
// been registered. Other registration errors may represent a lost receipt.
var ErrAttachmentRegistrationAborted = errors.New("attachment registration aborted")

// AttachmentStore commits registration, its audit, and its task atomically.
// Registration and retirement must serialize on the upload reservation.
// A retired or missing reservation cannot register an attachment.
type AttachmentStore interface {
	ReserveAttachmentUpload(ctx context.Context, objectKey string) error
	FindAttachmentRegistration(ctx context.Context, ownerID uuid.UUID, idempotencyKey, requestHash string) (AttachmentRegistrationOutcome, error)
	RegisterAttachmentAndEnqueue(ctx context.Context, value attachment.Attachment, entry audit.Entry, args ProcessAttachmentArgs, idempotencyKey, requestHash string) (AttachmentRegistrationOutcome, error)
	ExpiredAttachmentUploads(ctx context.Context, limit int) ([]string, error)
	RetireAttachmentUpload(ctx context.Context, objectKey string) (bool, error)
	ForgetAttachmentUpload(ctx context.Context, objectKey string) error
	GetAttachment(ctx context.Context, actor identity.User, id uuid.UUID) (attachment.Attachment, error)
	GetAttachmentForProcessing(ctx context.Context, id uuid.UUID) (attachment.Attachment, error)
	ListDiagnosticSessionAttachments(ctx context.Context, actor identity.User, sessionID uuid.UUID, query AttachmentListQuery) (AttachmentList, error)
	ListWorkOrderAttachments(ctx context.Context, actor identity.User, workOrderID uuid.UUID, query AttachmentListQuery) (AttachmentList, error)
	ValidateDiagnosticAttachments(ctx context.Context, actor identity.User, sessionID uuid.UUID, ids []uuid.UUID) error
	LinkDiagnosticMessage(ctx context.Context, messageID uuid.UUID, ids []uuid.UUID) error
	MarkAttachmentProcessing(ctx context.Context, id uuid.UUID, now time.Time) (bool, error)
	MarkAttachmentReady(ctx context.Context, id uuid.UUID, now time.Time) error
	MarkAttachmentFailed(ctx context.Context, id uuid.UUID, reason string, now time.Time) error
}

type AttachmentTargetAuthorizer interface {
	GetDiagnosticSession(ctx context.Context, actor identity.User, id uuid.UUID) (diagnosis.Session, error)
	GetWorkOrder(ctx context.Context, actor identity.User, id uuid.UUID) (workorder.WorkOrder, error)
}
