package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/postgres"
	riveradapter "github.com/zhoujianlin/DeviceCopilot/internal/adapters/river"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform/config"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	jobID := flag.Int64("job-id", 0, "River job ID to retry")
	revisionIDValue := flag.String("revision-id", "", "knowledge revision ID to retry through the Go application flow")
	actorIDValue := flag.String("actor-id", "", "admin user ID; defaults to WORKER_ACTOR_ID or the first admin")
	idempotencyKey := flag.String("idempotency-key", "", "idempotency key for a revision retry")
	flag.Parse()
	if strings.TrimSpace(*revisionIDValue) != "" {
		return retryRevision(*revisionIDValue, *actorIDValue, *idempotencyKey)
	}
	if *jobID <= 0 {
		return fmt.Errorf("--job-id or --revision-id is required")
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if err := cfg.ValidateForWorker(); err != nil {
		return fmt.Errorf("validate config: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := postgres.New(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns, cfg.DatabaseMinConns)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer store.Close()
	queue, err := riveradapter.New(riveradapter.Options{
		Pool:        store.Pool,
		Handler:     application.UnavailableKnowledgeRevisionHandler{},
		MaxWorkers:  cfg.RiverMaxWorkers,
		JobTimeout:  cfg.WorkerJobTimeout,
		MaxAttempts: cfg.WorkerMaxAttempts,
	})
	if err != nil {
		return fmt.Errorf("build River client: %w", err)
	}
	if err := queue.RetryJob(ctx, *jobID); err != nil {
		return fmt.Errorf("retry River job %d: %w", *jobID, err)
	}
	fmt.Printf("retried River job %d\n", *jobID)
	return nil
}

func retryRevision(revisionIDValue, actorIDValue, idempotencyKey string) error {
	revisionID, err := uuid.Parse(strings.TrimSpace(revisionIDValue))
	if err != nil {
		return fmt.Errorf("parse --revision-id: %w", err)
	}
	if strings.TrimSpace(actorIDValue) == "" {
		actorIDValue = strings.TrimSpace(os.Getenv("WORKER_ACTOR_ID"))
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if err := cfg.ValidateForWorker(); err != nil {
		return fmt.Errorf("validate config: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := postgres.New(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns, cfg.DatabaseMinConns)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer store.Close()
	if strings.TrimSpace(actorIDValue) == "" {
		if err := store.Pool.QueryRow(ctx, `SELECT id FROM users WHERE role = 'admin' ORDER BY created_at, id LIMIT 1`).Scan(&actorIDValue); err != nil {
			return fmt.Errorf("find retry actor: %w", err)
		}
	}
	actorID, err := uuid.Parse(strings.TrimSpace(actorIDValue))
	if err != nil {
		return fmt.Errorf("parse retry actor: %w", err)
	}
	actor, err := store.FindUserByID(ctx, actorID)
	if err != nil {
		return fmt.Errorf("find retry actor: %w", err)
	}
	queue, err := riveradapter.New(riveradapter.Options{
		Pool: store.Pool, Handler: application.UnavailableKnowledgeRevisionHandler{}, MaxWorkers: cfg.RiverMaxWorkers,
		JobTimeout: cfg.WorkerJobTimeout, MaxAttempts: cfg.WorkerMaxAttempts,
	})
	if err != nil {
		return fmt.Errorf("build River client: %w", err)
	}
	knowledgeStore := store.WithKnowledgeTaskInserter(queue)
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store: knowledgeStore, Objects: memory.NewObjectStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{},
	})
	if err != nil {
		return fmt.Errorf("build knowledge service: %w", err)
	}
	if strings.TrimSpace(idempotencyKey) == "" {
		idempotencyKey = "knowledge-retry:" + revisionID.String()
	}
	value, err := service.RetryRevision(ctx, actor, revisionID, idempotencyKey)
	if err != nil {
		return fmt.Errorf("retry knowledge revision %s: %w", revisionID, err)
	}
	fmt.Printf("retried knowledge revision %s status=%s\n", revisionID, value.Revision.Status)
	return nil
}
