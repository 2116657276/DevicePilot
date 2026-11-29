package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/minio"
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
	manifestPath := flag.String("manifest", "", "path to a registered source manifest JSON")
	filePath := flag.String("file", "", "path to the original local file")
	actorIDValue := flag.String("actor-id", "", "admin or support_agent user ID")
	contentTypeValue := flag.String("content-type", "", "optional MIME type assertion; must match manifest file_media_type")
	flag.Parse()
	if strings.TrimSpace(*manifestPath) == "" || strings.TrimSpace(*filePath) == "" || strings.TrimSpace(*actorIDValue) == "" {
		return fmt.Errorf("--manifest, --file and --actor-id are required")
	}

	actorID, err := uuid.Parse(strings.TrimSpace(*actorIDValue))
	if err != nil {
		return fmt.Errorf("parse --actor-id: %w", err)
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if err := cfg.ValidateForWorker(); err != nil {
		return fmt.Errorf("validate config: %w", err)
	}
	manifestData, err := os.ReadFile(*manifestPath)
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}
	manifest, err := application.ParseSourceManifest(manifestData)
	if err != nil {
		return fmt.Errorf("parse manifest: %w", err)
	}
	content, err := os.ReadFile(*filePath)
	if err != nil {
		return fmt.Errorf("read original file: %w", err)
	}
	contentType := strings.TrimSpace(manifest.FileMediaType)
	if override := strings.TrimSpace(*contentTypeValue); override != "" && !strings.EqualFold(override, contentType) {
		return fmt.Errorf("--content-type %q conflicts with manifest file_media_type %q", override, contentType)
	}

	ctx := context.Background()
	store, err := postgres.New(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns, cfg.DatabaseMinConns)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer store.Close()
	actor, err := store.FindUserByID(ctx, actorID)
	if err != nil {
		return fmt.Errorf("find actor: %w", err)
	}
	objectStore, err := minio.New(cfg.MinIOEndpoint, cfg.MinIOAccessKey, cfg.MinIOSecretKey, cfg.MinIOBucket, cfg.MinIOUseSSL)
	if err != nil {
		return fmt.Errorf("build MinIO store: %w", err)
	}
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
	knowledgeStore := store.WithKnowledgeTaskInserter(queue)
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store: knowledgeStore, Objects: objectStore, Clock: platform.RealClock{}, IDs: platform.RandomIDs{},
	})
	if err != nil {
		return fmt.Errorf("build knowledge service: %w", err)
	}
	registered, err := service.RegisterSource(ctx, manifest.ToRegisterCommand(actor, contentType, content))
	if err != nil {
		return fmt.Errorf("register source: %w", err)
	}
	return json.NewEncoder(os.Stdout).Encode(struct {
		SourceID   string `json:"source_id"`
		RevisionID string `json:"revision_id"`
		TaskID     int64  `json:"task_id"`
		TaskKind   string `json:"task_kind"`
		Created    bool   `json:"created"`
		ObjectKey  string `json:"object_key"`
	}{
		SourceID: registered.Source.SourceID, RevisionID: registered.Revision.ID.String(), TaskID: registered.Task.ID,
		TaskKind: registered.Task.Kind, Created: registered.Created, ObjectKey: registered.Object.Key,
	})
}
