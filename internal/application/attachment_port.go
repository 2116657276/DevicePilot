package application

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain/attachment"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/workorder"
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

// AttachmentStore is the transactional metadata boundary. Implementations
// must keep the first attachment row and its River task in one PostgreSQL
// transaction. Object bytes are written before this call; the application
// removes the fresh object on ordinary registration failures.
type AttachmentStore interface {
	RegisterAttachmentAndEnqueue(ctx context.Context, value attachment.Attachment, entry audit.Entry, args ProcessAttachmentArgs, idempotencyKey, requestHash string) (AttachmentRegistrationOutcome, error)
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
	ListWorkOrders(ctx context.Context, actor identity.User) ([]workorder.WorkOrder, error)
}
