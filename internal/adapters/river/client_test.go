package river

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	riverqueue "github.com/riverqueue/river"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
)

func TestParseRevisionWorkerDelegatesValidJob(t *testing.T) {
	revisionID := uuid.New()
	args, err := application.NewParseRevisionArgs(revisionID)
	if err != nil {
		t.Fatal(err)
	}
	var got application.ParseRevisionArgs
	worker := &ParseRevisionWorker{Handler: application.KnowledgeRevisionJobHandlerFunc(func(_ context.Context, value application.ParseRevisionArgs) error {
		got = value
		return nil
	})}

	if err := worker.Work(context.Background(), &riverqueue.Job[application.ParseRevisionArgs]{Args: args}); err != nil {
		t.Fatal(err)
	}
	if got != args {
		t.Fatalf("handler received %+v, want %+v", got, args)
	}
}

func TestParseRevisionWorkerCancelsMalformedJob(t *testing.T) {
	worker := &ParseRevisionWorker{Handler: application.UnavailableKnowledgeRevisionHandler{}}
	err := worker.Work(context.Background(), &riverqueue.Job[application.ParseRevisionArgs]{Args: application.ParseRevisionArgs{RevisionID: uuid.New()}})
	var cancelErr *riverqueue.JobCancelError
	if !errors.As(err, &cancelErr) {
		t.Fatalf("expected River cancellation error, got %v", err)
	}
}

func TestParseRevisionWorkerRetriesDependencyFailure(t *testing.T) {
	args, err := application.NewParseRevisionArgs(uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	worker := &ParseRevisionWorker{Handler: application.UnavailableKnowledgeRevisionHandler{}}
	err = worker.Work(context.Background(), &riverqueue.Job[application.ParseRevisionArgs]{Args: args})
	if !errors.Is(err, domain.ErrDependency) {
		t.Fatalf("expected dependency error to remain retryable, got %v", err)
	}
	var cancelErr *riverqueue.JobCancelError
	if errors.As(err, &cancelErr) {
		t.Fatalf("dependency failure must not cancel the job: %v", err)
	}
}

func TestParseRevisionWorkerCancelsPermanentHandlerErrors(t *testing.T) {
	args, err := application.NewParseRevisionArgs(uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	worker := &ParseRevisionWorker{Handler: application.KnowledgeRevisionJobHandlerFunc(func(context.Context, application.ParseRevisionArgs) error {
		return domain.ErrConflict
	})}
	err = worker.Work(context.Background(), &riverqueue.Job[application.ParseRevisionArgs]{Args: args})
	var cancelErr *riverqueue.JobCancelError
	if !errors.As(err, &cancelErr) {
		t.Fatalf("expected permanent error to cancel job, got %v", err)
	}
	if !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("cancellation must preserve original error, got %v", err)
	}
}
