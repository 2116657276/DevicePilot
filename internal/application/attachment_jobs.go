package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/attachment"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

const (
	DiagnosticAttachmentProcessTaskKind    = "diagnostic_attachment_process"
	DiagnosticAttachmentProcessTaskVersion = "diagnostic-attachment.process.v1"
)

type ProcessAttachmentArgs struct {
	AttachmentID uuid.UUID `json:"attachment_id"`
	TaskVersion  string    `json:"task_version"`
}

func NewProcessAttachmentArgs(id uuid.UUID) (ProcessAttachmentArgs, error) {
	args := ProcessAttachmentArgs{AttachmentID: id, TaskVersion: DiagnosticAttachmentProcessTaskVersion}
	if err := args.Validate(); err != nil {
		return ProcessAttachmentArgs{}, err
	}
	return args, nil
}

func (a ProcessAttachmentArgs) Kind() string { return DiagnosticAttachmentProcessTaskKind }

func (a ProcessAttachmentArgs) Validate() error {
	if a.AttachmentID == uuid.Nil || strings.TrimSpace(a.TaskVersion) != DiagnosticAttachmentProcessTaskVersion {
		return domain.ErrValidation
	}
	return nil
}

func (a ProcessAttachmentArgs) IdempotencyKey() string {
	return fmt.Sprintf("attachment-process:%s:%s", a.AttachmentID, a.TaskVersion)
}

type AttachmentJobHandler interface {
	HandleAttachmentProcess(context.Context, ProcessAttachmentArgs) error
}

type AttachmentJobHandlerFunc func(context.Context, ProcessAttachmentArgs) error

func (f AttachmentJobHandlerFunc) HandleAttachmentProcess(ctx context.Context, args ProcessAttachmentArgs) error {
	if f == nil {
		return domain.ErrDependency
	}
	return f(ctx, args)
}

type UnavailableAttachmentHandler struct{}

func (UnavailableAttachmentHandler) HandleAttachmentProcess(context.Context, ProcessAttachmentArgs) error {
	return errors.Join(domain.ErrDependency, errors.New("attachment validation orchestration is not configured"))
}

type AttachmentProcessor struct {
	Service *AttachmentService
}

func (p AttachmentProcessor) HandleAttachmentProcess(ctx context.Context, args ProcessAttachmentArgs) error {
	if p.Service == nil {
		return domain.ErrDependency
	}
	return p.Service.Process(ctx, args)
}

type AttachmentObjectReader interface {
	ReadContent(context.Context, string, int64) ([]byte, error)
}

// AttachmentObjectDeleter is optional so the shared knowledge object-store
// port stays minimal. The production MinIO adapter and the memory adapter
// implement it to remove bytes written by an idempotent replay before the
// database discovers the existing business result.
type AttachmentObjectDeleter interface {
	Delete(context.Context, string) error
}

// AttachmentService owns object ACL, upload validation and the bounded
// processing state machine. It never exposes object bytes to callers.
type AttachmentService struct {
	store      AttachmentStore
	objects    ObjectStore
	reader     AttachmentObjectReader
	authorizer AttachmentTargetAuthorizer
	clock      Clock
	ids        IDGenerator
	maxBytes   int64
}

type AttachmentServiceOptions struct {
	Store      AttachmentStore
	Objects    ObjectStore
	Authorizer AttachmentTargetAuthorizer
	Clock      Clock
	IDs        IDGenerator
	MaxBytes   int64
}

func NewAttachmentService(options AttachmentServiceOptions) (*AttachmentService, error) {
	if options.Store == nil || options.Objects == nil || options.Clock == nil || options.IDs == nil {
		return nil, fmt.Errorf("%w: incomplete attachment dependencies", domain.ErrValidation)
	}
	if options.MaxBytes <= 0 || options.MaxBytes > 10<<20 {
		return nil, fmt.Errorf("%w: attachment size limit must be between 1 byte and 10 MiB", domain.ErrValidation)
	}
	reader, ok := options.Objects.(AttachmentObjectReader)
	if !ok {
		return nil, fmt.Errorf("%w: attachment object reader is not configured", domain.ErrDependency)
	}
	return &AttachmentService{store: options.Store, objects: options.Objects, reader: reader, authorizer: options.Authorizer, clock: options.Clock, ids: options.IDs, maxBytes: options.MaxBytes}, nil
}

type UploadAttachmentCommand struct {
	Actor          identity.User
	SessionID      *uuid.UUID
	WorkOrderID    *uuid.UUID
	FileName       string
	MediaType      string
	Content        []byte
	IdempotencyKey string
}

type AttachmentDownload struct {
	Attachment attachment.Attachment
	URL        string
	ExpiresAt  time.Time
}

func (s *AttachmentService) Upload(ctx context.Context, command UploadAttachmentCommand) (AttachmentRegistrationOutcome, error) {
	if command.Actor.ID == uuid.Nil || (command.SessionID == nil && command.WorkOrderID == nil) || (command.SessionID != nil && command.WorkOrderID != nil) || len(command.Content) == 0 || int64(len(command.Content)) > s.maxBytes || len(strings.TrimSpace(command.IdempotencyKey)) < 16 || len(command.IdempotencyKey) > 128 {
		return AttachmentRegistrationOutcome{}, domain.ErrValidation
	}
	if command.SessionID != nil {
		if s.authorizer == nil {
			return AttachmentRegistrationOutcome{}, domain.ErrDependency
		}
		if _, err := s.authorizer.GetDiagnosticSession(ctx, command.Actor, *command.SessionID); err != nil {
			return AttachmentRegistrationOutcome{}, err
		}
	}
	if command.WorkOrderID != nil {
		if s.authorizer == nil {
			return AttachmentRegistrationOutcome{}, domain.ErrDependency
		}
		orders, err := s.authorizer.ListWorkOrders(ctx, command.Actor)
		if err != nil {
			return AttachmentRegistrationOutcome{}, err
		}
		visible := false
		for _, order := range orders {
			if order.ID == *command.WorkOrderID {
				visible = true
				break
			}
		}
		if !visible {
			return AttachmentRegistrationOutcome{}, domain.ErrNotFound
		}
	}
	fileName := sanitizeFileName(command.FileName)
	mediaType, err := attachment.MediaTypeForUpload(command.MediaType, fileName)
	if err != nil {
		return AttachmentRegistrationOutcome{}, err
	}
	now := s.clock.Now().UTC()
	id := s.ids.New()
	sum := sha256.Sum256(command.Content)
	digest := hex.EncodeToString(sum[:])
	objectKey := fmt.Sprintf("diagnostic-attachments/%s/%s/%s", command.Actor.ID, id, digest)
	value := attachment.Attachment{ID: id, SessionID: command.SessionID, WorkOrderID: command.WorkOrderID, OwnerID: command.Actor.ID, ObjectKey: objectKey, FileName: fileName, MediaType: mediaType, SizeBytes: int64(len(command.Content)), SHA256: digest, Status: attachment.StatusUploaded, CreatedAt: now, UpdatedAt: now}
	if err := value.Validate(); err != nil {
		return AttachmentRegistrationOutcome{}, err
	}
	stored, err := s.objects.Put(ctx, objectKey, mediaType, command.Content)
	if err != nil {
		return AttachmentRegistrationOutcome{}, fmt.Errorf("store diagnostic attachment: %w", err)
	}
	if stored.Key != objectKey || stored.Size != value.SizeBytes || !strings.EqualFold(stored.SHA256, digest) {
		s.deleteUnregisteredObject(ctx, objectKey)
		return AttachmentRegistrationOutcome{}, domain.ErrConflict
	}
	args, err := NewProcessAttachmentArgs(id)
	if err != nil {
		s.deleteUnregisteredObject(ctx, objectKey)
		return AttachmentRegistrationOutcome{}, err
	}
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "diagnostic_attachment", id, "upload", now)
	requestHash := hashValue(struct {
		SessionID   *uuid.UUID
		WorkOrderID *uuid.UUID
		FileName    string
		MediaType   string
		SizeBytes   int64
		SHA256      string
	}{command.SessionID, command.WorkOrderID, fileName, mediaType, value.SizeBytes, digest})
	outcome, err := s.store.RegisterAttachmentAndEnqueue(ctx, value, entry, args, strings.TrimSpace(command.IdempotencyKey), requestHash)
	if err != nil {
		s.deleteUnregisteredObject(ctx, objectKey)
		return AttachmentRegistrationOutcome{}, err
	}
	if !outcome.Created {
		s.deleteUnregisteredObject(ctx, objectKey)
	}
	return outcome, nil
}

func (s *AttachmentService) deleteUnregisteredObject(ctx context.Context, objectKey string) {
	deleter, ok := s.objects.(AttachmentObjectDeleter)
	if !ok {
		return
	}
	// The key contains a fresh UUID, so it cannot identify a committed
	// attachment. Preserve the caller's cancellation state only long enough to
	// make cleanup best-effort without delaying an API response indefinitely.
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = deleter.Delete(cleanupCtx, objectKey)
}

func sanitizeFileName(value string) string {
	value = strings.TrimSpace(filepath.Base(value))
	if value == "." || value == "/" || value == "" {
		return "attachment.txt"
	}
	if len([]rune(value)) > attachment.MaxFileNameLength {
		value = string([]rune(value)[:attachment.MaxFileNameLength])
	}
	return value
}

func (s *AttachmentService) ListSession(ctx context.Context, actor identity.User, sessionID uuid.UUID, query AttachmentListQuery) (AttachmentList, error) {
	if sessionID == uuid.Nil {
		return AttachmentList{}, domain.ErrValidation
	}
	if s.authorizer == nil {
		return AttachmentList{}, domain.ErrDependency
	}
	if _, err := s.authorizer.GetDiagnosticSession(ctx, actor, sessionID); err != nil {
		return AttachmentList{}, err
	}
	return s.store.ListDiagnosticSessionAttachments(ctx, actor, sessionID, query)
}

func (s *AttachmentService) ListWorkOrder(ctx context.Context, actor identity.User, workOrderID uuid.UUID, query AttachmentListQuery) (AttachmentList, error) {
	if workOrderID == uuid.Nil {
		return AttachmentList{}, domain.ErrValidation
	}
	if s.authorizer == nil {
		return AttachmentList{}, domain.ErrDependency
	}
	orders, err := s.authorizer.ListWorkOrders(ctx, actor)
	if err != nil {
		return AttachmentList{}, err
	}
	visible := false
	for _, order := range orders {
		if order.ID == workOrderID {
			visible = true
			break
		}
	}
	if !visible {
		return AttachmentList{}, domain.ErrNotFound
	}
	return s.store.ListWorkOrderAttachments(ctx, actor, workOrderID, query)
}

func (s *AttachmentService) Get(ctx context.Context, actor identity.User, id uuid.UUID) (attachment.Attachment, error) {
	if id == uuid.Nil {
		return attachment.Attachment{}, domain.ErrValidation
	}
	return s.store.GetAttachment(ctx, actor, id)
}

func (s *AttachmentService) Download(ctx context.Context, actor identity.User, id uuid.UUID) (AttachmentDownload, error) {
	value, err := s.Get(ctx, actor, id)
	if err != nil {
		return AttachmentDownload{}, err
	}
	if value.Status == attachment.StatusRejected {
		return AttachmentDownload{}, domain.ErrNotFound
	}
	const expiry = 5 * time.Minute
	url, err := s.objects.PresignGet(ctx, value.ObjectKey, expiry)
	if err != nil {
		return AttachmentDownload{}, err
	}
	return AttachmentDownload{Attachment: value, URL: url, ExpiresAt: s.clock.Now().UTC().Add(expiry)}, nil
}

func (s *AttachmentService) ValidateDiagnosticReferences(ctx context.Context, actor identity.User, sessionID uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	if len(ids) > 5 || sessionID == uuid.Nil {
		return domain.ErrValidation
	}
	seen := make(map[uuid.UUID]struct{}, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			return domain.ErrValidation
		}
		if _, ok := seen[id]; ok {
			return domain.ErrValidation
		}
		seen[id] = struct{}{}
	}
	return s.store.ValidateDiagnosticAttachments(ctx, actor, sessionID, ids)
}

func (s *AttachmentService) Process(ctx context.Context, args ProcessAttachmentArgs) error {
	if err := args.Validate(); err != nil {
		return err
	}
	value, err := s.store.GetAttachmentForProcessing(ctx, args.AttachmentID)
	if err != nil {
		return err
	}
	changed, err := s.store.MarkAttachmentProcessing(ctx, value.ID, s.clock.Now().UTC())
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	content, err := s.reader.ReadContent(ctx, value.ObjectKey, s.maxBytes+1)
	if err != nil {
		_ = s.store.MarkAttachmentFailed(ctx, value.ID, "object_read_failed", s.clock.Now().UTC())
		return err
	}
	if int64(len(content)) != value.SizeBytes || int64(len(content)) > s.maxBytes {
		_ = s.store.MarkAttachmentFailed(ctx, value.ID, "size_mismatch", s.clock.Now().UTC())
		return domain.ErrConflict
	}
	sum := sha256.Sum256(content)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), value.SHA256) || !utf8.Valid(content) {
		_ = s.store.MarkAttachmentFailed(ctx, value.ID, "content_validation_failed", s.clock.Now().UTC())
		return domain.ErrConflict
	}
	if !attachment.IsSupportedMediaType(value.MediaType) {
		_ = s.store.MarkAttachmentFailed(ctx, value.ID, "media_type_not_allowed", s.clock.Now().UTC())
		return domain.ErrValidation
	}
	return s.store.MarkAttachmentReady(ctx, value.ID, s.clock.Now().UTC())
}
