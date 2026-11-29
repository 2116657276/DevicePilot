package workorder

import (
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
)

type CommentVisibility string

const (
	CommentCustomer CommentVisibility = "customer"
	CommentInternal CommentVisibility = "internal"
)

func (v CommentVisibility) Valid() bool {
	return v == CommentCustomer || v == CommentInternal
}

type Comment struct {
	ID          uuid.UUID
	WorkOrderID uuid.UUID
	ActorID     uuid.UUID
	Visibility  CommentVisibility
	Body        string
	CreatedAt   time.Time
}

func NewComment(id, workOrderID, actorID uuid.UUID, visibility CommentVisibility, body string, now time.Time) (Comment, error) {
	body = strings.TrimSpace(body)
	if id == uuid.Nil || workOrderID == uuid.Nil || actorID == uuid.Nil || !visibility.Valid() || body == "" || len([]rune(body)) > 4000 {
		return Comment{}, domain.ErrValidation
	}
	return Comment{ID: id, WorkOrderID: workOrderID, ActorID: actorID, Visibility: visibility, Body: body, CreatedAt: now.UTC()}, nil
}

type RepairResult struct {
	WorkOrderID  uuid.UUID
	ActualFault  string
	Resolution   string
	Verification string
	PartsUsed    string
	RecordedBy   uuid.UUID
	RecordedAt   time.Time
	UpdatedAt    time.Time
}

func NewRepairResult(workOrderID, recordedBy uuid.UUID, actualFault, resolution, verification, partsUsed string, now time.Time) (RepairResult, error) {
	actualFault = strings.TrimSpace(actualFault)
	resolution = strings.TrimSpace(resolution)
	verification = strings.TrimSpace(verification)
	partsUsed = strings.TrimSpace(partsUsed)
	if workOrderID == uuid.Nil || recordedBy == uuid.Nil || actualFault == "" || resolution == "" || verification == "" || len([]rune(actualFault)) > 4000 || len([]rune(resolution)) > 4000 || len([]rune(verification)) > 4000 || len([]rune(partsUsed)) > 2000 {
		return RepairResult{}, domain.ErrValidation
	}
	now = now.UTC()
	return RepairResult{WorkOrderID: workOrderID, ActualFault: actualFault, Resolution: resolution, Verification: verification, PartsUsed: partsUsed, RecordedBy: recordedBy, RecordedAt: now, UpdatedAt: now}, nil
}
