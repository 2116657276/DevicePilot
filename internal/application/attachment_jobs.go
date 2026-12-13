package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/text/encoding"
	"golang.org/x/text/transform"

	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/attachment"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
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

type AttachmentObjectDeleter interface {
	Delete(context.Context, string) error
}

type AttachmentObjectStatter interface {
	StatAttachment(context.Context, string) (StoredObject, error)
}

// AttachmentService owns object ACL, upload validation and the bounded
// processing state machine. It never exposes object bytes to callers.
type AttachmentService struct {
	store             AttachmentStore
	objects           ObjectStore
	reader            AttachmentObjectReader
	authorizer        AttachmentTargetAuthorizer
	clock             Clock
	ids               IDGenerator
	maxBytes          int64
	chaosProcessDelay time.Duration
}

type AttachmentServiceOptions struct {
	Store             AttachmentStore
	Objects           ObjectStore
	Authorizer        AttachmentTargetAuthorizer
	Clock             Clock
	IDs               IDGenerator
	MaxBytes          int64
	ChaosProcessDelay time.Duration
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
	return &AttachmentService{store: options.Store, objects: options.Objects, reader: reader, authorizer: options.Authorizer, clock: options.Clock, ids: options.IDs, maxBytes: options.MaxBytes, chaosProcessDelay: options.ChaosProcessDelay}, nil
}

type UploadAttachmentCommand struct {
	Actor          identity.User
	SessionID      *uuid.UUID
	WorkOrderID    *uuid.UUID
	FileName       string
	MediaType      string
	Content        []byte
	Staged         *StagedUpload
	IdempotencyKey string
}

type AttachmentDownload struct {
	Attachment attachment.Attachment
	URL        string
	ExpiresAt  time.Time
}

func (s *AttachmentService) Upload(ctx context.Context, command UploadAttachmentCommand) (AttachmentRegistrationOutcome, error) {
	size, digest := command.Staged.metadata(command.Content)
	if command.Actor.ID == uuid.Nil || (command.SessionID == nil && command.WorkOrderID == nil) || (command.SessionID != nil && command.WorkOrderID != nil) || size == 0 || size > s.maxBytes || len(strings.TrimSpace(command.IdempotencyKey)) < 16 || len(command.IdempotencyKey) > 128 {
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
		if _, err := s.authorizer.GetWorkOrder(ctx, command.Actor, *command.WorkOrderID); err != nil {
			return AttachmentRegistrationOutcome{}, err
		}
	}
	fileName := sanitizeFileName(command.FileName)
	mediaType, err := attachment.MediaTypeForUpload(command.MediaType, fileName)
	if err != nil {
		return AttachmentRegistrationOutcome{}, err
	}
	now := s.clock.Now().UTC()
	id := s.ids.New()
	objectKey := fmt.Sprintf("diagnostic-attachments/%s/%s/%s", command.Actor.ID, id, digest)
	value := attachment.Attachment{ID: id, SessionID: command.SessionID, WorkOrderID: command.WorkOrderID, OwnerID: command.Actor.ID, ObjectKey: objectKey, FileName: fileName, MediaType: mediaType, SizeBytes: size, SHA256: digest, Status: attachment.StatusUploaded, CreatedAt: now, UpdatedAt: now}
	if err := value.Validate(); err != nil {
		return AttachmentRegistrationOutcome{}, err
	}
	args, err := NewProcessAttachmentArgs(id)
	if err != nil {
		return AttachmentRegistrationOutcome{}, err
	}
	key := strings.TrimSpace(command.IdempotencyKey)
	requestHash := hashValue(struct {
		SessionID   *uuid.UUID
		WorkOrderID *uuid.UUID
		FileName    string
		MediaType   string
		SizeBytes   int64
		SHA256      string
	}{command.SessionID, command.WorkOrderID, fileName, mediaType, value.SizeBytes, digest})

	existing, err := s.store.FindAttachmentRegistration(ctx, value.OwnerID, key, requestHash)
	if err == nil {
		return s.verifyAttachmentReplay(ctx, existing)
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return AttachmentRegistrationOutcome{}, err
	}

	// Start the deadline before reserving so a stalled request cannot start a
	// new PUT after its reservation has aged into the cleanup window.
	uploadCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if err := s.store.ReserveAttachmentUpload(uploadCtx, objectKey); err != nil {
		return AttachmentRegistrationOutcome{}, err
	}
	stored, err := command.Staged.put(uploadCtx, s.objects, objectKey, mediaType, command.Content)
	if err != nil {
		// PUT may have completed even when its response or subsequent Stat failed.
		return AttachmentRegistrationOutcome{}, fmt.Errorf("store diagnostic attachment: %w", err)
	}
	if stored.Key != objectKey || stored.Size != value.SizeBytes || !strings.EqualFold(stored.SHA256, digest) {
		s.deleteUnregisteredObject(ctx, objectKey)
		return AttachmentRegistrationOutcome{}, domain.ErrConflict
	}

	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "diagnostic_attachment", id, "upload", now)
	outcome, err := s.store.RegisterAttachmentAndEnqueue(uploadCtx, value, entry, args, key, requestHash)
	if errors.Is(err, ErrAttachmentRegistrationAborted) {
		s.deleteUnregisteredObject(ctx, objectKey)
		return AttachmentRegistrationOutcome{}, err
	}
	if err != nil {
		reconcileCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		replay, lookupErr := s.store.FindAttachmentRegistration(reconcileCtx, value.OwnerID, key, requestHash)
		if lookupErr == nil {
			return s.verifyAttachmentReplay(reconcileCtx, replay)
		}
		if errors.Is(lookupErr, domain.ErrIdempotencyConflict) {
			return AttachmentRegistrationOutcome{}, lookupErr
		}
		return AttachmentRegistrationOutcome{}, fmt.Errorf("%w: attachment registration could not be confirmed", domain.ErrDependency)
	}
	if !outcome.Created {
		if outcome.Attachment.ObjectKey != objectKey {
			s.deleteUnregisteredObject(ctx, objectKey)
		}
		return s.verifyAttachmentReplay(ctx, outcome)
	}
	return outcome, nil
}

func (s *AttachmentService) verifyAttachmentReplay(ctx context.Context, outcome AttachmentRegistrationOutcome) (AttachmentRegistrationOutcome, error) {
	value := outcome.Attachment
	if statter, ok := s.objects.(AttachmentObjectStatter); ok {
		stored, err := statter.StatAttachment(ctx, value.ObjectKey)
		if err != nil || stored.Size != value.SizeBytes || !strings.EqualFold(stored.SHA256, value.SHA256) {
			return AttachmentRegistrationOutcome{}, fmt.Errorf("%w: registered attachment object is unavailable", domain.ErrDependency)
		}
	} else {
		content, err := s.reader.ReadContent(ctx, value.ObjectKey, value.SizeBytes)
		sum := sha256.Sum256(content)
		if err != nil || int64(len(content)) != value.SizeBytes || !strings.EqualFold(hex.EncodeToString(sum[:]), value.SHA256) {
			return AttachmentRegistrationOutcome{}, fmt.Errorf("%w: registered attachment object is unavailable", domain.ErrDependency)
		}
	}
	return outcome, nil
}

func (s *AttachmentService) deleteUnregisteredObject(ctx context.Context, objectKey string) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.reclaimAttachmentUpload(cleanupCtx, objectKey)
}

// SweepAttachmentUploads reclaims a bounded batch without holding a database
// connection while MinIO is called. A failed deletion remains eligible for retry.
func (s *AttachmentService) SweepAttachmentUploads(ctx context.Context) error {
	keys, err := s.store.ExpiredAttachmentUploads(ctx, 32)
	if err != nil {
		return err
	}
	var sweepErr error
	for _, key := range keys {
		cleanupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := s.reclaimAttachmentUpload(cleanupCtx, key)
		cancel()
		if err != nil {
			sweepErr = errors.Join(sweepErr, err)
		}
		if ctx.Err() != nil {
			break
		}
	}
	return sweepErr
}

func (s *AttachmentService) reclaimAttachmentUpload(ctx context.Context, key string) error {
	deleter, ok := s.objects.(AttachmentObjectDeleter)
	if !ok {
		return domain.ErrDependency
	}
	retired, err := s.store.RetireAttachmentUpload(ctx, key)
	if err != nil || !retired {
		return err
	}
	if err := deleter.Delete(ctx, key); err != nil {
		return err
	}
	return s.store.ForgetAttachmentUpload(ctx, key)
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
	if _, err := s.authorizer.GetWorkOrder(ctx, actor, workOrderID); err != nil {
		return AttachmentList{}, err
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
	if s.chaosProcessDelay > 0 {
		timer := time.NewTimer(s.chaosProcessDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	sum := sha256.New()
	validator := transform.NewWriter(sum, encoding.UTF8Validator)
	counter := &countingWriter{Writer: validator}
	if src, ok := s.reader.(interface {
		ReadInto(context.Context, string, int64, io.Writer) error
	}); ok {
		err = src.ReadInto(ctx, value.ObjectKey, s.maxBytes+1, counter)
	} else {
		var data []byte
		data, err = s.reader.ReadContent(ctx, value.ObjectKey, s.maxBytes+1)
		if err == nil {
			_, err = counter.Write(data)
		}
	}
	if closeErr := validator.Close(); err == nil {
		err = closeErr
	}
	if err != nil && !errors.Is(err, encoding.ErrInvalidUTF8) {
		_ = s.store.MarkAttachmentFailed(ctx, value.ID, "object_read_failed", s.clock.Now().UTC())
		return err
	}
	if err == nil && (counter.size != value.SizeBytes || counter.size > s.maxBytes) {
		_ = s.store.MarkAttachmentFailed(ctx, value.ID, "size_mismatch", s.clock.Now().UTC())
		return domain.ErrConflict
	}
	if err != nil || !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), value.SHA256) {
		_ = s.store.MarkAttachmentFailed(ctx, value.ID, "content_validation_failed", s.clock.Now().UTC())
		return domain.ErrConflict
	}
	if !attachment.IsSupportedMediaType(value.MediaType) {
		_ = s.store.MarkAttachmentFailed(ctx, value.ID, "media_type_not_allowed", s.clock.Now().UTC())
		return domain.ErrValidation
	}
	return s.store.MarkAttachmentReady(ctx, value.ID, s.clock.Now().UTC())
}

type countingWriter struct {
	io.Writer
	size int64
}

func (w *countingWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	w.size += int64(n)
	return n, err
}
