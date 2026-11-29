package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	. "github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

type fakeTaskQueue struct {
	record   TaskRecord
	retries  int
	listSeen TaskQuery
	replays  map[string]fakeTaskReplay
}

type fakeTaskReplay struct {
	hash   string
	record TaskRecord
}

func (q *fakeTaskQueue) ListTasks(_ context.Context, query TaskQuery) (TaskList, error) {
	q.listSeen = query
	return TaskList{Items: []TaskRecord{q.record}}, nil
}

func (q *fakeTaskQueue) GetTask(_ context.Context, _ int64) (TaskRecord, error) {
	return q.record, nil
}

func (q *fakeTaskQueue) RetryTask(_ context.Context, command TaskRetryCommand) (TaskRecord, error) {
	if replay, ok := q.replays[command.IdempotencyKey]; ok {
		if replay.hash != command.RequestHash {
			return TaskRecord{}, domain.ErrIdempotencyConflict
		}
		return replay.record, nil
	}
	if command.TaskID != q.record.ID || !isKnownTaskKind(q.record.Kind) {
		return TaskRecord{}, domain.ErrNotFound
	}
	if !q.record.Retryable {
		if q.record.State != "available" && q.record.State != "pending" && q.record.State != "scheduled" && q.record.State != "running" {
			return TaskRecord{}, domain.ErrConflict
		}
		q.storeReplay(command)
		return q.record, nil
	}
	q.retries++
	q.record.State = "available"
	q.record.Retryable = false
	q.storeReplay(command)
	return q.record, nil
}

func (q *fakeTaskQueue) storeReplay(command TaskRetryCommand) {
	if q.replays == nil {
		q.replays = make(map[string]fakeTaskReplay)
	}
	q.replays[command.IdempotencyKey] = fakeTaskReplay{hash: command.RequestHash, record: q.record}
}

func isKnownTaskKind(kind string) bool {
	return kind == DiagnosticAttachmentProcessTaskKind || kind == KnowledgeRevisionParseTaskKind
}

func TestTaskServiceEnforcesAdminFiltersAndSafeRetry(t *testing.T) {
	queue := &fakeTaskQueue{record: TaskRecord{ID: 12, Kind: DiagnosticAttachmentProcessTaskKind, State: "retryable", Attempt: 2, MaxAttempts: 5, CreatedAt: time.Now().UTC(), Retryable: true}}
	service, err := NewTaskService(queue)
	if err != nil {
		t.Fatal(err)
	}
	customer := identity.User{Role: identity.RoleCustomer}
	admin := identity.User{ID: uuid.New(), Role: identity.RoleAdmin}
	if _, err := service.List(context.Background(), customer, TaskQuery{}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("customer list error = %v", err)
	}
	if _, err := service.List(context.Background(), admin, TaskQuery{Kind: "unknown"}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("invalid kind error = %v", err)
	}
	page, err := service.List(context.Background(), admin, TaskQuery{Kind: DiagnosticAttachmentProcessTaskKind, Limit: 10})
	if err != nil || len(page.Items) != 1 || queue.listSeen.Limit != 10 {
		t.Fatalf("admin list = %#v, %v", page, err)
	}
	if _, err := service.Retry(context.Background(), admin, queue.record.ID, "short"); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("short idempotency key error = %v", err)
	}
	if _, err := service.Retry(context.Background(), admin, queue.record.ID, "task-retry-key-0001"); err != nil || queue.retries != 1 {
		t.Fatalf("retry = %d, %v", queue.retries, err)
	}
	if _, err := service.Retry(context.Background(), admin, queue.record.ID, "task-retry-key-0001"); err != nil || queue.retries != 1 {
		t.Fatalf("idempotent retry = %d, %v", queue.retries, err)
	}
	if _, err := service.Retry(context.Background(), admin, queue.record.ID+1, "task-retry-key-0001"); !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatalf("key reuse with another task error = %v", err)
	}
	if _, err := service.Retry(context.Background(), customer, queue.record.ID, "task-retry-key-0002"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("customer retry error = %v", err)
	}
}

func TestTaskServiceDoesNotDuplicateActiveRetry(t *testing.T) {
	queue := &fakeTaskQueue{record: TaskRecord{ID: 13, Kind: KnowledgeRevisionParseTaskKind, State: "running", Retryable: false}}
	service, err := NewTaskService(queue)
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.Retry(context.Background(), identity.User{ID: uuid.New(), Role: identity.RoleAdmin}, queue.record.ID, "task-retry-key-0003")
	if err != nil || result.State != "running" || queue.retries != 0 {
		t.Fatalf("active retry = %#v, %v (retries=%d)", result, err, queue.retries)
	}
}
