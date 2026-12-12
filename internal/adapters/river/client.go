// Package river adapts the PostgreSQL-backed River queue to application ports.
package river

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	riverqueue "github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
)

// QueueKnowledgeParse carries document parsing and embedding jobs.
const QueueKnowledgeParse = "knowledge_parse"

type Options struct {
	Pool                  *pgxpool.Pool
	Handler               application.KnowledgeRevisionJobHandler
	AttachmentHandler     application.AttachmentJobHandler
	MaxWorkers            int
	DisableKnowledgeQueue bool
	JobTimeout            time.Duration
	RescueStuckJobsAfter  time.Duration
	MaxAttempts           int
	Logger                *slog.Logger
}

type Client struct {
	client *riverqueue.Client[pgx.Tx]
	pool   *pgxpool.Pool
}

func New(options Options) (*Client, error) {
	if options.Pool == nil || options.Handler == nil {
		return nil, fmt.Errorf("%w: incomplete river dependencies", domain.ErrValidation)
	}
	if options.MaxWorkers <= 0 {
		options.MaxWorkers = 2
	}
	if options.MaxWorkers > 1000 {
		return nil, fmt.Errorf("%w: river worker count is too large", domain.ErrValidation)
	}
	if options.JobTimeout <= 0 {
		options.JobTimeout = 10 * time.Minute
	}
	if options.RescueStuckJobsAfter <= 0 {
		options.RescueStuckJobsAfter = max(options.JobTimeout+2*time.Minute, 15*time.Minute)
	}
	if options.RescueStuckJobsAfter < options.JobTimeout {
		return nil, fmt.Errorf("%w: rescue stuck jobs duration must be >= job timeout", domain.ErrValidation)
	}
	if options.MaxAttempts <= 0 {
		options.MaxAttempts = 8
	}
	if options.MaxAttempts > 100 {
		return nil, fmt.Errorf("%w: river max attempts is too large", domain.ErrValidation)
	}

	workers := riverqueue.NewWorkers()
	riverqueue.AddWorker(workers, &ParseRevisionWorker{Handler: options.Handler})
	if options.AttachmentHandler == nil {
		options.AttachmentHandler = application.UnavailableAttachmentHandler{}
	}
	riverqueue.AddWorker(workers, &AttachmentWorker{Handler: options.AttachmentHandler})
	queueConfig := map[string]riverqueue.QueueConfig{
		riverqueue.QueueDefault: {MaxWorkers: options.MaxWorkers},
	}
	if !options.DisableKnowledgeQueue {
		queueConfig[QueueKnowledgeParse] = riverqueue.QueueConfig{MaxWorkers: 1}
	}
	client, err := riverqueue.NewClient(riverpgxv5.New(options.Pool), &riverqueue.Config{
		Logger:               options.Logger,
		Workers:              workers,
		Queues:               queueConfig,
		JobTimeout:           options.JobTimeout,
		RescueStuckJobsAfter: options.RescueStuckJobsAfter,
		MaxAttempts:          options.MaxAttempts,
		SoftStopTimeout:      30 * time.Second,
	})
	if err != nil {
		return nil, err
	}
	return &Client{client: client, pool: options.Pool}, nil
}

func (c *Client) Start(ctx context.Context) error {
	if c == nil || c.client == nil {
		return fmt.Errorf("%w: river client is not configured", domain.ErrDependency)
	}
	return c.client.Start(ctx)
}

func (c *Client) Stop(ctx context.Context) error {
	if c == nil || c.client == nil {
		return nil
	}
	return c.client.Stop(ctx)
}

func (c *Client) Stopped() <-chan struct{} {
	if c == nil || c.client == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return c.client.Stopped()
}

// EnqueueKnowledgeRevisionParse uses River's unique-by-args constraint. A
// duplicate request for the same revision and task version returns the
// existing job instead of creating a second parser run.
func (c *Client) EnqueueKnowledgeRevisionParse(ctx context.Context, args application.ParseRevisionArgs) (application.EnqueuedTask, error) {
	if c == nil || c.client == nil {
		return application.EnqueuedTask{}, fmt.Errorf("%w: river client is not configured", domain.ErrDependency)
	}
	if err := args.Validate(); err != nil {
		return application.EnqueuedTask{}, err
	}
	result, err := c.client.Insert(ctx, args, &riverqueue.InsertOpts{Queue: QueueKnowledgeParse, UniqueOpts: riverqueue.UniqueOpts{ByArgs: true}})
	if err != nil {
		return application.EnqueuedTask{}, err
	}
	return application.EnqueuedTask{ID: result.Job.ID, Kind: result.Job.Kind, State: string(result.Job.State)}, nil
}

// EnqueueKnowledgeRevisionParseTx inserts the same unique job using the
// caller's PostgreSQL transaction. Business rows and their first processing
// task therefore become visible together.
func (c *Client) EnqueueKnowledgeRevisionParseTx(ctx context.Context, tx pgx.Tx, args application.ParseRevisionArgs) (application.EnqueuedTask, error) {
	if c == nil || c.client == nil || tx == nil {
		return application.EnqueuedTask{}, fmt.Errorf("%w: river transaction is not configured", domain.ErrDependency)
	}
	if err := args.Validate(); err != nil {
		return application.EnqueuedTask{}, err
	}
	result, err := c.client.InsertTx(ctx, tx, args, &riverqueue.InsertOpts{Queue: QueueKnowledgeParse, UniqueOpts: riverqueue.UniqueOpts{ByArgs: true}})
	if err != nil {
		return application.EnqueuedTask{}, err
	}
	return application.EnqueuedTask{ID: result.Job.ID, Kind: result.Job.Kind, State: string(result.Job.State)}, nil
}

func (c *Client) EnqueueAttachmentProcess(ctx context.Context, args application.ProcessAttachmentArgs) (application.EnqueuedTask, error) {
	if c == nil || c.client == nil {
		return application.EnqueuedTask{}, fmt.Errorf("%w: river client is not configured", domain.ErrDependency)
	}
	if err := args.Validate(); err != nil {
		return application.EnqueuedTask{}, err
	}
	result, err := c.client.Insert(ctx, args, &riverqueue.InsertOpts{UniqueOpts: riverqueue.UniqueOpts{ByArgs: true}})
	if err != nil {
		return application.EnqueuedTask{}, err
	}
	return application.EnqueuedTask{ID: result.Job.ID, Kind: result.Job.Kind, State: string(result.Job.State)}, nil
}

func (c *Client) EnqueueAttachmentProcessTx(ctx context.Context, tx pgx.Tx, args application.ProcessAttachmentArgs) (application.EnqueuedTask, error) {
	if c == nil || c.client == nil || tx == nil {
		return application.EnqueuedTask{}, fmt.Errorf("%w: river transaction is not configured", domain.ErrDependency)
	}
	if err := args.Validate(); err != nil {
		return application.EnqueuedTask{}, err
	}
	result, err := c.client.InsertTx(ctx, tx, args, &riverqueue.InsertOpts{UniqueOpts: riverqueue.UniqueOpts{ByArgs: true}})
	if err != nil {
		return application.EnqueuedTask{}, err
	}
	return application.EnqueuedTask{ID: result.Job.ID, Kind: result.Job.Kind, State: string(result.Job.State)}, nil
}

// RetryJob reactivates an explicitly identified failed or cancelled River
// job. The caller must decide which business revision is safe to retry.
func (c *Client) RetryJob(ctx context.Context, jobID int64) error {
	if c == nil || c.client == nil || jobID <= 0 {
		return fmt.Errorf("%w: invalid river job retry", domain.ErrValidation)
	}
	_, err := c.client.JobRetry(ctx, jobID)
	return err
}

func (c *Client) ListTasks(ctx context.Context, query application.TaskQuery) (application.TaskList, error) {
	if c == nil || c.client == nil {
		return application.TaskList{}, fmt.Errorf("%w: river client is not configured", domain.ErrDependency)
	}
	if query.Limit < 1 || query.Limit > application.MaxPageSize || query.BeforeID < 0 {
		return application.TaskList{}, domain.ErrValidation
	}
	params := riverqueue.NewJobListParams().First(int(query.Limit+1)).OrderBy(riverqueue.JobListOrderByID, riverqueue.SortOrderDesc)
	if query.Kind != "" {
		params = params.Kinds(query.Kind)
	} else {
		params = params.Kinds(application.DiagnosticAttachmentProcessTaskKind, application.KnowledgeRevisionParseTaskKind)
	}
	if query.State != "" {
		params = params.States(rivertype.JobState(query.State))
	}
	if query.BeforeID > 0 {
		params = params.Where("id < @before_id", riverqueue.NamedArgs{"before_id": query.BeforeID})
	}
	result, err := c.client.JobList(ctx, params)
	if err != nil {
		return application.TaskList{}, err
	}
	items := make([]application.TaskRecord, 0, len(result.Jobs))
	for _, job := range result.Jobs {
		if !applicationTaskKindAllowed(job.Kind) {
			continue
		}
		items = append(items, taskRecordFromRiver(job))
	}
	page := application.TaskList{Items: items}
	if int64(len(items)) > query.Limit {
		page.Items = items[:query.Limit]
		page.NextBefore = page.Items[len(page.Items)-1].ID
	}
	return page, nil
}

func (c *Client) GetTask(ctx context.Context, id int64) (application.TaskRecord, error) {
	if c == nil || c.client == nil || id <= 0 {
		return application.TaskRecord{}, domain.ErrValidation
	}
	result, err := c.client.JobList(ctx, riverqueue.NewJobListParams().IDs(id))
	if err != nil {
		return application.TaskRecord{}, err
	}
	if len(result.Jobs) == 0 || !applicationTaskKindAllowed(result.Jobs[0].Kind) {
		return application.TaskRecord{}, domain.ErrNotFound
	}
	return taskRecordFromRiver(result.Jobs[0]), nil
}

func (c *Client) RetryTask(ctx context.Context, command application.TaskRetryCommand) (application.TaskRecord, error) {
	if c == nil || c.client == nil || c.pool == nil || command.ActorID == uuid.Nil || command.TaskID <= 0 || strings.TrimSpace(command.IdempotencyKey) == "" || strings.TrimSpace(command.RequestHash) == "" {
		return application.TaskRecord{}, domain.ErrValidation
	}
	tx, err := c.pool.Begin(ctx)
	if err != nil {
		return application.TaskRecord{}, fmt.Errorf("begin task retry: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// idempotency_records has no row before the first request. A scoped advisory
	// lock closes that insert race while keeping unrelated task retries fully
	// concurrent.
	lockKey := fmt.Sprintf("%s:admin_task_retry:%s", command.ActorID, command.IdempotencyKey)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, lockKey); err != nil {
		return application.TaskRecord{}, err
	}
	var existingHash string
	var existingResponse []byte
	err = tx.QueryRow(ctx, `SELECT request_hash, response_json FROM idempotency_records WHERE actor_id = $1 AND action = $2 AND idempotency_key = $3 FOR UPDATE`, command.ActorID, "admin_task_retry", command.IdempotencyKey).Scan(&existingHash, &existingResponse)
	if err == nil {
		if existingHash != command.RequestHash {
			return application.TaskRecord{}, domain.ErrIdempotencyConflict
		}
		var replay application.TaskRecord
		if err := json.Unmarshal(existingResponse, &replay); err != nil {
			return application.TaskRecord{}, fmt.Errorf("decode task retry replay: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return application.TaskRecord{}, err
		}
		return replay, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return application.TaskRecord{}, err
	}

	job, err := c.client.JobGetTx(ctx, tx, command.TaskID)
	if errors.Is(err, rivertype.ErrNotFound) {
		return application.TaskRecord{}, domain.ErrNotFound
	}
	if err != nil {
		return application.TaskRecord{}, err
	}
	if !applicationTaskKindAllowed(job.Kind) {
		return application.TaskRecord{}, domain.ErrNotFound
	}
	result := taskRecordFromRiver(job)
	if result.Retryable {
		job, err = c.client.JobRetryTx(ctx, tx, command.TaskID)
		if err != nil {
			return application.TaskRecord{}, err
		}
		result = taskRecordFromRiver(job)
	} else if result.State != "available" && result.State != "pending" && result.State != "scheduled" && result.State != "running" {
		return application.TaskRecord{}, domain.ErrConflict
	}
	response, err := json.Marshal(result)
	if err != nil {
		return application.TaskRecord{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO idempotency_records (id, actor_id, action, object_id, idempotency_key, request_hash, response_json, created_at) VALUES ($1, $2, $3, NULL, $4, $5, $6, $7)`, uuid.New(), command.ActorID, "admin_task_retry", command.IdempotencyKey, command.RequestHash, response, time.Now().UTC()); err != nil {
		return application.TaskRecord{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return application.TaskRecord{}, err
	}
	return result, nil
}

func applicationTaskKindAllowed(kind string) bool {
	return kind == application.DiagnosticAttachmentProcessTaskKind || kind == application.KnowledgeRevisionParseTaskKind
}

func taskRecordFromRiver(job *rivertype.JobRow) application.TaskRecord {
	record := application.TaskRecord{ID: job.ID, Kind: job.Kind, State: string(job.State), Attempt: job.Attempt, MaxAttempts: job.MaxAttempts, CreatedAt: job.CreatedAt, ScheduledAt: riverTimePointer(job.ScheduledAt), AttemptedAt: job.AttemptedAt, FinalizedAt: job.FinalizedAt}
	record.Retryable = applicationTaskKindAllowed(job.Kind) && (job.State == rivertype.JobStateRetryable || job.State == rivertype.JobStateDiscarded || job.State == rivertype.JobStateCancelled)
	if len(job.Errors) > 0 {
		record.ErrorClass = classifyRiverError(job.Errors[len(job.Errors)-1].Error)
	}
	return record
}

func riverTimePointer(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	copy := value
	return &copy
}

func classifyRiverError(value string) string {
	value = strings.ToLower(value)
	switch {
	case strings.Contains(value, "validation"), strings.Contains(value, "invalid"):
		return "validation"
	case strings.Contains(value, "dependency"), strings.Contains(value, "unavailable"), strings.Contains(value, "timeout"):
		return "dependency"
	default:
		return "worker_error"
	}
}

// ParseRevisionWorker translates application errors into River behavior:
// dependency and context errors remain retryable, while malformed or stale
// business inputs are cancelled so they do not consume all retry attempts.
type ParseRevisionWorker struct {
	riverqueue.WorkerDefaults[application.ParseRevisionArgs]
	Handler application.KnowledgeRevisionJobHandler
}

type AttachmentWorker struct {
	riverqueue.WorkerDefaults[application.ProcessAttachmentArgs]
	Handler application.AttachmentJobHandler
}

func (w *AttachmentWorker) Work(ctx context.Context, job *riverqueue.Job[application.ProcessAttachmentArgs]) error {
	if job == nil {
		return riverqueue.JobCancel(errors.New("river delivered a nil attachment job"))
	}
	if err := job.Args.Validate(); err != nil {
		return riverqueue.JobCancel(fmt.Errorf("invalid attachment job: %w", err))
	}
	if w == nil || w.Handler == nil {
		return errors.Join(domain.ErrDependency, errors.New("attachment handler is not configured"))
	}
	err := w.Handler.HandleAttachmentProcess(ctx, job.Args)
	if err == nil {
		return nil
	}
	if errors.Is(err, domain.ErrValidation) || errors.Is(err, domain.ErrForbidden) || errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrConflict) || errors.Is(err, domain.ErrIdempotencyConflict) {
		return riverqueue.JobCancel(err)
	}
	return err
}

func (w *ParseRevisionWorker) Work(ctx context.Context, job *riverqueue.Job[application.ParseRevisionArgs]) error {
	if job == nil {
		return riverqueue.JobCancel(errors.New("river delivered a nil knowledge job"))
	}
	if err := job.Args.Validate(); err != nil {
		return riverqueue.JobCancel(fmt.Errorf("invalid knowledge revision job: %w", err))
	}
	if w == nil || w.Handler == nil {
		return errors.Join(domain.ErrDependency, errors.New("knowledge revision handler is not configured"))
	}
	err := w.Handler.HandleKnowledgeRevisionParse(ctx, job.Args)
	if err == nil {
		return nil
	}
	if errors.Is(err, domain.ErrValidation) || errors.Is(err, domain.ErrForbidden) || errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrConflict) || errors.Is(err, domain.ErrIdempotencyConflict) {
		return riverqueue.JobCancel(err)
	}
	return err
}

var _ application.KnowledgeTaskQueue = (*Client)(nil)
var _ application.TaskQueue = (*Client)(nil)
