package application

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

type TaskQuery struct {
	Kind     string
	State    string
	Limit    int64
	BeforeID int64
}

type TaskRecord struct {
	ID          int64
	Kind        string
	State       string
	Attempt     int
	MaxAttempts int
	CreatedAt   time.Time
	ScheduledAt *time.Time
	AttemptedAt *time.Time
	FinalizedAt *time.Time
	ErrorClass  string
	Retryable   bool
}

type TaskList struct {
	Items      []TaskRecord
	NextBefore int64
}

// TaskRetryCommand carries the complete retry intent to the transactional
// queue adapter. Persisting the key there keeps an HTTP retry and the River
// state transition in the same database transaction.
type TaskRetryCommand struct {
	ActorID        uuid.UUID
	TaskID         int64
	IdempotencyKey string
	RequestHash    string
}

type TaskQueue interface {
	ListTasks(context.Context, TaskQuery) (TaskList, error)
	GetTask(context.Context, int64) (TaskRecord, error)
	RetryTask(context.Context, TaskRetryCommand) (TaskRecord, error)
}

type TaskService struct {
	queue TaskQueue
}

func NewTaskService(queue TaskQueue) (*TaskService, error) {
	if queue == nil {
		return nil, fmt.Errorf("%w: task queue is not configured", domain.ErrDependency)
	}
	return &TaskService{queue: queue}, nil
}

func (s *TaskService) List(ctx context.Context, actor identity.User, query TaskQuery) (TaskList, error) {
	if actor.Role != identity.RoleAdmin {
		return TaskList{}, domain.ErrForbidden
	}
	if query.Limit == 0 {
		query.Limit = DefaultPageSize
	}
	if query.Limit < 1 || query.Limit > MaxPageSize || query.BeforeID < 0 || !validTaskFilter(query.Kind, query.State) {
		return TaskList{}, domain.ErrValidation
	}
	return s.queue.ListTasks(ctx, query)
}

func (s *TaskService) Get(ctx context.Context, actor identity.User, id int64) (TaskRecord, error) {
	if actor.Role != identity.RoleAdmin {
		return TaskRecord{}, domain.ErrForbidden
	}
	if id <= 0 {
		return TaskRecord{}, domain.ErrValidation
	}
	return s.queue.GetTask(ctx, id)
}

func (s *TaskService) Retry(ctx context.Context, actor identity.User, id int64, idempotencyKey string) (TaskRecord, error) {
	if actor.Role != identity.RoleAdmin {
		return TaskRecord{}, domain.ErrForbidden
	}
	key := strings.TrimSpace(idempotencyKey)
	if id <= 0 || len(key) < 16 || len(key) > 128 {
		return TaskRecord{}, domain.ErrValidation
	}
	return s.queue.RetryTask(ctx, TaskRetryCommand{
		ActorID:        actor.ID,
		TaskID:         id,
		IdempotencyKey: key,
		RequestHash:    hashValue(struct{ TaskID int64 }{TaskID: id}),
	})
}

func validTaskFilter(kind, state string) bool {
	return (strings.TrimSpace(kind) == "" || isAllowedTaskKind(kind)) && (strings.TrimSpace(state) == "" || isAllowedTaskState(state))
}

func isAllowedTaskKind(kind string) bool {
	return kind == DiagnosticAttachmentProcessTaskKind || kind == KnowledgeRevisionParseTaskKind
}

func isAllowedTaskState(state string) bool {
	switch state {
	case "available", "pending", "running", "scheduled", "retryable", "cancelled", "completed", "discarded":
		return true
	default:
		return false
	}
}
