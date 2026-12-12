package memory

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/attachment"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
)

type attachmentUpload struct {
	expiresAt, cleanupAfter time.Time
	retired                 bool
}

func (s *Store) ReserveAttachmentUpload(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.attachmentUploads[key]; exists {
		return domain.ErrConflict
	}
	now := time.Now()
	s.attachmentUploads[key] = attachmentUpload{expiresAt: now.Add(15 * time.Minute), cleanupAfter: now.Add(20 * time.Minute)}
	return nil
}

func (s *Store) FindAttachmentRegistration(_ context.Context, ownerID uuid.UUID, key, requestHash string) (application.AttachmentRegistrationOutcome, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.findAttachmentRegistration(ownerID, key, requestHash)
}

func (s *Store) findAttachmentRegistration(ownerID uuid.UUID, key, requestHash string) (application.AttachmentRegistrationOutcome, error) {
	existing, ok := s.attachmentsByKey[ownerID.String()+":"+strings.TrimSpace(key)]
	if !ok {
		return application.AttachmentRegistrationOutcome{}, domain.ErrNotFound
	}
	if existing.requestHash != requestHash {
		return application.AttachmentRegistrationOutcome{}, domain.ErrIdempotencyConflict
	}
	return application.AttachmentRegistrationOutcome{Attachment: cloneAttachment(s.attachments[existing.value.ID]), Task: existing.task}, nil
}

func (s *Store) RegisterAttachmentAndEnqueue(_ context.Context, value attachment.Attachment, entry audit.Entry, _ application.ProcessAttachmentArgs, idempotencyKey, requestHash string) (outcome application.AttachmentRegistrationOutcome, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() {
		if err != nil {
			err = errors.Join(application.ErrAttachmentRegistrationAborted, err)
		}
	}()
	if err := value.Validate(); err != nil || strings.TrimSpace(idempotencyKey) == "" {
		return application.AttachmentRegistrationOutcome{}, domain.ErrValidation
	}
	replay, err := s.findAttachmentRegistration(value.OwnerID, idempotencyKey, requestHash)
	if !errors.Is(err, domain.ErrNotFound) {
		return replay, err
	}
	upload, reserved := s.attachmentUploads[value.ObjectKey]
	if !reserved || upload.retired || !upload.expiresAt.After(time.Now()) {
		return application.AttachmentRegistrationOutcome{}, domain.ErrDependency
	}
	delete(s.attachmentUploads, value.ObjectKey)
	key := value.OwnerID.String() + ":" + strings.TrimSpace(idempotencyKey)
	s.nextAttachmentTask++
	taskID := s.nextAttachmentTask
	value.TaskID = &taskID
	s.attachments[value.ID] = value
	s.attachmentsByKey[key] = attachmentIdempotency{requestHash: requestHash, value: value, task: application.EnqueuedTask{ID: taskID, Kind: application.DiagnosticAttachmentProcessTaskKind, State: "available"}}
	s.auditEntries = append(s.auditEntries, entry)
	return application.AttachmentRegistrationOutcome{Attachment: cloneAttachment(value), Task: application.EnqueuedTask{ID: taskID, Kind: application.DiagnosticAttachmentProcessTaskKind, State: "available"}, Created: true}, nil
}

func (s *Store) ExpiredAttachmentUploads(_ context.Context, limit int) ([]string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	now := time.Now()
	var keys []string
	for key, upload := range s.attachmentUploads {
		if !upload.cleanupAfter.After(now) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys[:min(len(keys), limit)], nil
}

func (s *Store) RetireAttachmentUpload(_ context.Context, key string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	upload, exists := s.attachmentUploads[key]
	now := time.Now()
	if !exists || (upload.retired && upload.cleanupAfter.After(now)) {
		return false, nil
	}
	upload.retired = true
	upload.cleanupAfter = now.Add(time.Minute)
	s.attachmentUploads[key] = upload
	return true, nil
}

func (s *Store) ForgetAttachmentUpload(_ context.Context, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.attachmentUploads[key].retired {
		delete(s.attachmentUploads, key)
	}
	return nil
}

func (s *Store) GetAttachment(_ context.Context, actor identity.User, id uuid.UUID) (attachment.Attachment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.attachments[id]
	if !ok || !s.canSeeAttachment(actor, value) {
		return attachment.Attachment{}, domain.ErrNotFound
	}
	return cloneAttachment(value), nil
}

func (s *Store) GetAttachmentForProcessing(_ context.Context, id uuid.UUID) (attachment.Attachment, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.attachments[id]
	if !ok {
		return attachment.Attachment{}, domain.ErrNotFound
	}
	return cloneAttachment(value), nil
}

func (s *Store) ListDiagnosticSessionAttachments(_ context.Context, actor identity.User, sessionID uuid.UUID, query application.AttachmentListQuery) (application.AttachmentList, error) {
	if query.Limit < 1 || query.Limit > application.MaxPageSize {
		return application.AttachmentList{}, domain.ErrValidation
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]attachment.Attachment, 0)
	for _, value := range s.attachments {
		if value.SessionID == nil || *value.SessionID != sessionID || !s.canSeeAttachment(actor, value) || !attachmentCursorBefore(value, query.After) {
			continue
		}
		items = append(items, cloneAttachment(value))
	}
	sortAttachments(items)
	return attachmentPage(items, query.Limit), nil
}

func (s *Store) ListWorkOrderAttachments(_ context.Context, actor identity.User, workOrderID uuid.UUID, query application.AttachmentListQuery) (application.AttachmentList, error) {
	if query.Limit < 1 || query.Limit > application.MaxPageSize {
		return application.AttachmentList{}, domain.ErrValidation
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]attachment.Attachment, 0)
	for _, value := range s.attachments {
		if value.WorkOrderID == nil || *value.WorkOrderID != workOrderID || !s.canSeeAttachment(actor, value) || !attachmentCursorBefore(value, query.After) {
			continue
		}
		items = append(items, cloneAttachment(value))
	}
	sortAttachments(items)
	return attachmentPage(items, query.Limit), nil
}

func (s *Store) ValidateDiagnosticAttachments(_ context.Context, actor identity.User, sessionID uuid.UUID, ids []uuid.UUID) error {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, id := range ids {
		value, ok := s.attachments[id]
		if !ok || value.SessionID == nil || *value.SessionID != sessionID || !s.canSeeAttachment(actor, value) || !value.CanReference() {
			return domain.ErrNotFound
		}
	}
	return nil
}

func (s *Store) LinkDiagnosticMessage(_ context.Context, _ uuid.UUID, _ []uuid.UUID) error {
	return nil
}

func (s *Store) MarkAttachmentProcessing(_ context.Context, id uuid.UUID, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.attachments[id]
	if !ok {
		return false, domain.ErrNotFound
	}
	if value.Status == attachment.StatusReady {
		return false, nil
	}
	value.Status = attachment.StatusProcessing
	value.UpdatedAt = now.UTC()
	s.attachments[id] = value
	return true, nil
}

func (s *Store) MarkAttachmentReady(_ context.Context, id uuid.UUID, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.attachments[id]
	if !ok {
		return domain.ErrNotFound
	}
	value.Status = attachment.StatusReady
	value.FailureReason = ""
	value.UpdatedAt = now.UTC()
	processed := now.UTC()
	value.ProcessedAt = &processed
	s.attachments[id] = value
	return nil
}

func (s *Store) MarkAttachmentFailed(_ context.Context, id uuid.UUID, reason string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	value, ok := s.attachments[id]
	if !ok {
		return domain.ErrNotFound
	}
	value.Status = attachment.StatusFailed
	value.FailureReason = reason
	value.UpdatedAt = now.UTC()
	s.attachments[id] = value
	return nil
}

type attachmentIdempotency struct {
	requestHash string
	value       attachment.Attachment
	task        application.EnqueuedTask
}

func (s *Store) canSeeAttachment(actor identity.User, value attachment.Attachment) bool {
	if actor.Role == identity.RoleAdmin || value.OwnerID == actor.ID {
		return true
	}
	if value.SessionID != nil && (actor.Role == identity.RoleSupportAgent || actor.Role == identity.RoleTechnician) {
		return true
	}
	if value.WorkOrderID != nil {
		order, ok := s.workOrders[*value.WorkOrderID]
		return ok && canSeeWorkOrder(actor, order)
	}
	return false
}

func cloneAttachment(value attachment.Attachment) attachment.Attachment {
	clone := value
	if value.SessionID != nil {
		id := *value.SessionID
		clone.SessionID = &id
	}
	if value.WorkOrderID != nil {
		id := *value.WorkOrderID
		clone.WorkOrderID = &id
	}
	if value.TaskID != nil {
		id := *value.TaskID
		clone.TaskID = &id
	}
	if value.ProcessedAt != nil {
		t := *value.ProcessedAt
		clone.ProcessedAt = &t
	}
	return clone
}

func attachmentCursorBefore(value attachment.Attachment, cursor *application.AttachmentCursor) bool {
	if cursor == nil {
		return true
	}
	if value.CreatedAt.Before(cursor.CreatedAt) {
		return true
	}
	return value.CreatedAt.Equal(cursor.CreatedAt) && value.ID.String() < cursor.ID.String()
}

func sortAttachments(values []attachment.Attachment) {
	sort.Slice(values, func(i, j int) bool {
		if values[i].CreatedAt.Equal(values[j].CreatedAt) {
			return values[i].ID.String() > values[j].ID.String()
		}
		return values[i].CreatedAt.After(values[j].CreatedAt)
	})
}

func attachmentPage(values []attachment.Attachment, limit int64) application.AttachmentList {
	result := application.AttachmentList{Items: values}
	if int64(len(values)) <= limit {
		return result
	}
	result.Items = values[:limit]
	last := result.Items[len(result.Items)-1]
	result.NextCursor = &application.AttachmentCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	return result
}

var _ application.AttachmentStore = (*Store)(nil)
