// Package river adapts the PostgreSQL-backed River queue to application ports.
package river

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	riverqueue "github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
)

type Options struct {
	Pool        *pgxpool.Pool
	Handler     application.KnowledgeRevisionJobHandler
	MaxWorkers  int
	JobTimeout  time.Duration
	MaxAttempts int
	Logger      *slog.Logger
}

type Client struct {
	client *riverqueue.Client[pgx.Tx]
}

func New(options Options) (*Client, error) {
	if options.Pool == nil || options.Handler == nil {
		return nil, fmt.Errorf("%w: incomplete river dependencies", domain.ErrValidation)
	}
	if options.MaxWorkers <= 0 {
		options.MaxWorkers = 4
	}
	if options.MaxWorkers > 1000 {
		return nil, fmt.Errorf("%w: river worker count is too large", domain.ErrValidation)
	}
	if options.JobTimeout <= 0 {
		options.JobTimeout = 10 * time.Minute
	}
	if options.MaxAttempts <= 0 {
		options.MaxAttempts = 8
	}
	if options.MaxAttempts > 100 {
		return nil, fmt.Errorf("%w: river max attempts is too large", domain.ErrValidation)
	}

	workers := riverqueue.NewWorkers()
	riverqueue.AddWorker(workers, &ParseRevisionWorker{Handler: options.Handler})
	queueConfig := map[string]riverqueue.QueueConfig{
		riverqueue.QueueDefault: {MaxWorkers: options.MaxWorkers},
	}
	client, err := riverqueue.NewClient(riverpgxv5.New(options.Pool), &riverqueue.Config{
		Logger:          options.Logger,
		Workers:         workers,
		Queues:          queueConfig,
		JobTimeout:      options.JobTimeout,
		MaxAttempts:     options.MaxAttempts,
		SoftStopTimeout: 30 * time.Second,
	})
	if err != nil {
		return nil, err
	}
	return &Client{client: client}, nil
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
	result, err := c.client.Insert(ctx, args, &riverqueue.InsertOpts{UniqueOpts: riverqueue.UniqueOpts{ByArgs: true}})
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

// ParseRevisionWorker translates application errors into River behavior:
// dependency and context errors remain retryable, while malformed or stale
// business inputs are cancelled so they do not consume all retry attempts.
type ParseRevisionWorker struct {
	riverqueue.WorkerDefaults[application.ParseRevisionArgs]
	Handler application.KnowledgeRevisionJobHandler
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
