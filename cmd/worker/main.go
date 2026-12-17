package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/adapters/ai"
	"github.com/2116657276/DevicePilot/internal/adapters/minio"
	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	riveradapter "github.com/2116657276/DevicePilot/internal/adapters/river"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/platform"
	"github.com/2116657276/DevicePilot/internal/platform/config"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("load config", "error", err)
		os.Exit(1)
	}
	if err := cfg.ValidateForWorker(); err != nil {
		logger.Error("invalid worker config", "error", err)
		os.Exit(1)
	}

	ctx := context.Background()
	store, err := postgres.New(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns, cfg.DatabaseMinConns)
	if err != nil {
		logger.Error("connect postgres", "error", err)
		os.Exit(1)
	}
	defer store.Close()

	var handler application.KnowledgeRevisionJobHandler = application.UnavailableKnowledgeRevisionHandler{}
	var attachmentHandler application.AttachmentJobHandler = application.UnavailableAttachmentHandler{}
	var attachmentService *application.AttachmentService
	var objectStore *minio.Store
	var objectErr error
	if cfg.MinIOEndpoint != "" && cfg.MinIOAccessKey != "" && cfg.MinIOSecretKey != "" {
		objectStore, objectErr = minio.NewWithOptions(cfg.MinIOEndpoint, cfg.MinIOAccessKey, cfg.MinIOSecretKey, cfg.MinIOBucket, minio.Options{
			Secure:    cfg.MinIOUseSSL,
			Region:    cfg.MinIORegion,
			PathStyle: cfg.MinIOForcePathStyle,
		})
		if objectErr != nil {
			logger.Warn("object storage orchestration disabled", "error", objectErr)
		}
	} else {
		logger.Warn("object storage orchestration disabled", "reason", "MinIO endpoint, access key, and secret key are required")
	}
	if cfg.KnowledgeOfflineOnly {
		logger.Info("knowledge parse queue paused for offline-only operation")
	} else if objectStore != nil && cfg.WorkerActorID != uuid.Nil && cfg.AIServiceURL != "" && cfg.InternalSharedSecret != "" {
		parser, parserErr := ai.NewDocumentParser(ai.DocumentParserOptions{BaseURL: cfg.AIServiceURL, SharedSecret: cfg.InternalSharedSecret, Timeout: cfg.WorkerJobTimeout - min(5*time.Second, cfg.WorkerJobTimeout/10)})
		actor, actorErr := store.FindUserByID(ctx, cfg.WorkerActorID)
		knowledgeService, serviceErr := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: store, Objects: objectStore, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}})
		if objectErr == nil && parserErr == nil && actorErr == nil && serviceErr == nil {
			handler = application.KnowledgeRevisionProcessor{Service: knowledgeService, Parser: parser, Actor: actor, ParserVersion: cfg.ParserVersion}
			logger.Info("knowledge parser orchestration enabled", "actor_id", actor.ID, "parser_version", cfg.ParserVersion)
		} else {
			logger.Warn("knowledge parser orchestration disabled", "parser_error", parserErr, "actor_error", actorErr, "application_error", serviceErr)
		}
	} else {
		logger.Warn("knowledge parser orchestration disabled", "reason", "WORKER_ACTOR_ID, AI_SERVICE_URL, shared secret, and MinIO client are required")
	}
	if objectStore != nil {
		var chaosDelay time.Duration
		if cfg.AppEnv == "local" {
			if raw := strings.TrimSpace(os.Getenv("DEVICEPILOT_CHAOS_WORKER_DELAY_MS")); raw != "" {
				if ms, parseErr := strconv.Atoi(raw); parseErr == nil && ms > 0 && ms <= 30000 {
					chaosDelay = time.Duration(ms) * time.Millisecond
					logger.Warn("chaos worker delay enabled (local test-only)", "delay_ms", ms)
				}
			}
		}
		var attachmentErr error
		attachmentService, attachmentErr = application.NewAttachmentService(application.AttachmentServiceOptions{Store: store, Objects: objectStore, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, MaxBytes: cfg.AttachmentMaxBytes, ChaosProcessDelay: chaosDelay})
		if attachmentErr != nil {
			logger.Warn("attachment validation orchestration disabled", "error", attachmentErr)
		} else {
			attachmentHandler = application.AttachmentProcessor{Service: attachmentService}
			logger.Info("diagnostic attachment validation enabled")
		}
	}

	queue, err := riveradapter.New(riveradapter.Options{
		Pool:                  store.Pool,
		Handler:               handler,
		AttachmentHandler:     attachmentHandler,
		MaxWorkers:            cfg.RiverMaxWorkers,
		DisableKnowledgeQueue: cfg.KnowledgeOfflineOnly,
		JobTimeout:            cfg.WorkerJobTimeout,
		RescueStuckJobsAfter:  cfg.WorkerRescueStuckJobsAfter,
		MaxAttempts:           cfg.WorkerMaxAttempts,
		Logger:                logger,
	})
	if err != nil {
		logger.Error("build River client", "error", err)
		os.Exit(1)
	}

	signalCtx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	knowledgeWorkers := 1
	if cfg.KnowledgeOfflineOnly {
		knowledgeWorkers = 0
	}
	logger.Info("worker starting", "default_workers", cfg.RiverMaxWorkers, "knowledge_parse_workers", knowledgeWorkers, "job_timeout", cfg.WorkerJobTimeout, "rescue_stuck_jobs_after", cfg.WorkerRescueStuckJobsAfter, "max_attempts", cfg.WorkerMaxAttempts)
	if err := queue.Start(signalCtx); err != nil {
		logger.Error("worker stopped during startup", "error", err)
		os.Exit(1)
	}
	waitStatsCtx, cancelWaitStats := context.WithCancel(signalCtx)
	waitStatsDone := make(chan struct{})
	go func() {
		defer close(waitStatsDone)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-waitStatsCtx.Done():
				return
			case <-ticker.C:
				stats := store.Pool.Stat()
				logger.Info("worker database pool wait", "empty_acquire_count", stats.EmptyAcquireCount(), "empty_acquire_wait_seconds_total", stats.EmptyAcquireWaitTime().Seconds(), "cancelled_acquires", stats.CanceledAcquireCount())
			}
		}
	}()
	if attachmentService != nil {
		sweepCtx, cancel := context.WithCancel(signalCtx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			sweepAttachmentUploads(sweepCtx, attachmentService, logger)
		}()
		<-queue.Stopped()
		cancel()
		<-done
	} else {
		<-queue.Stopped()
	}
	cancelWaitStats()
	<-waitStatsDone
	logger.Info("worker stopped")
}

func sweepAttachmentUploads(ctx context.Context, service *application.AttachmentService, logger *slog.Logger) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		batchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := service.SweepAttachmentUploads(batchCtx)
		cancel()
		if err != nil && ctx.Err() == nil {
			logger.Warn("attachment cleanup incomplete; expired uploads will be retried")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
