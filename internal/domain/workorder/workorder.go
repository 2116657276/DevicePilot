package workorder

import (
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
)

type Status string

const (
	StatusDraft      Status = "draft"
	StatusSubmitted  Status = "submitted"
	StatusAssigned   Status = "assigned"
	StatusProcessing Status = "processing"
	StatusResolved   Status = "resolved"
	StatusClosed     Status = "closed"
	StatusCancelled  Status = "cancelled"
	StatusRejected   Status = "rejected"
	StatusReopened   Status = "reopened"
)

func (s Status) Valid() bool {
	switch s {
	case StatusDraft, StatusSubmitted, StatusAssigned, StatusProcessing, StatusResolved, StatusClosed, StatusCancelled, StatusRejected, StatusReopened:
		return true
	default:
		return false
	}
}

type Priority string

const (
	PriorityLow    Priority = "low"
	PriorityNormal Priority = "normal"
	PriorityHigh   Priority = "high"
	PriorityUrgent Priority = "urgent"
)

type WorkOrder struct {
	ID                     uuid.UUID
	Number                 string
	DeviceID               uuid.UUID
	OwnerID                uuid.UUID
	Status                 Status
	Description            string
	Priority               Priority
	DraftHash              string
	ConfirmationTokenHash  []byte
	ConfirmationExpiresAt  time.Time
	ConfirmationConsumedAt *time.Time
	CreatedAt              time.Time
	UpdatedAt              time.Time
	AssignedTechnicianID   *uuid.UUID
}

type Event struct {
	Sequence    int64
	WorkOrderID uuid.UUID
	Type        string
	ActorID     uuid.UUID
	FromStatus  Status
	ToStatus    Status
	Data        map[string]any
	CreatedAt   time.Time
}

func NewDraft(id, deviceID, ownerID uuid.UUID, description string, priority Priority, draftHash string, tokenHash []byte, tokenExpiresAt, now time.Time) (WorkOrder, error) {
	description = strings.TrimSpace(description)
	if id == uuid.Nil || deviceID == uuid.Nil || ownerID == uuid.Nil || description == "" || len([]rune(description)) > 4000 || !priority.Valid() || strings.TrimSpace(draftHash) == "" || len(tokenHash) == 0 || !tokenExpiresAt.After(now) {
		return WorkOrder{}, domain.ErrValidation
	}
	now = now.UTC()
	return WorkOrder{
		ID:                    id,
		DeviceID:              deviceID,
		OwnerID:               ownerID,
		Status:                StatusDraft,
		Description:           description,
		Priority:              priority,
		DraftHash:             draftHash,
		ConfirmationTokenHash: append([]byte(nil), tokenHash...),
		ConfirmationExpiresAt: tokenExpiresAt.UTC(),
		CreatedAt:             now,
		UpdatedAt:             now,
	}, nil
}

func (p Priority) Valid() bool {
	switch p {
	case PriorityLow, PriorityNormal, PriorityHigh, PriorityUrgent:
		return true
	default:
		return false
	}
}

func (w *WorkOrder) Confirm(number string, now time.Time) error {
	if w.Status != StatusDraft {
		return domain.ErrConflict
	}
	if strings.TrimSpace(number) == "" {
		return domain.ErrValidation
	}
	w.Status = StatusSubmitted
	w.Number = number
	w.UpdatedAt = now.UTC()
	consumedAt := now.UTC()
	w.ConfirmationConsumedAt = &consumedAt
	return nil
}

func (w *WorkOrder) Transition(to Status, now time.Time) error {
	if !CanTransition(w.Status, to) {
		return domain.ErrInvalidTransition
	}
	w.Status = to
	w.UpdatedAt = now.UTC()
	return nil
}

func CanTransition(from, to Status) bool {
	switch from {
	case StatusDraft:
		return to == StatusSubmitted || to == StatusCancelled
	case StatusSubmitted:
		return to == StatusAssigned || to == StatusRejected || to == StatusCancelled
	case StatusAssigned:
		return to == StatusProcessing || to == StatusCancelled
	case StatusProcessing:
		return to == StatusResolved || to == StatusCancelled
	case StatusResolved:
		return to == StatusClosed || to == StatusReopened
	case StatusClosed:
		return to == StatusReopened
	case StatusReopened:
		return to == StatusAssigned || to == StatusProcessing || to == StatusCancelled
	default:
		return false
	}
}
