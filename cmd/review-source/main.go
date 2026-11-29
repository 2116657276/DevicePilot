package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/postgres"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
)

func main() {
	manifestPath := flag.String("manifest", "", "source registry manifest JSON")
	actorID := flag.String("actor-id", os.Getenv("SOURCE_REVIEW_ACTOR_ID"), "admin actor UUID")
	idempotencyKey := flag.String("idempotency-key", "", "idempotent governance update key")
	allowExternal := flag.Bool("allow-external-processing", false, "set allow_external_processing=true for this fixed revision")
	status := flag.String("review-status", "", "optional governance status override: pending, approved, or rejected")
	reviewerID := flag.String("reviewer-id", "", "optional reviewer UUID override")
	reviewedAt := flag.String("reviewed-at", "", "optional reviewed_at RFC3339 override")
	allowedUse := flag.String("allowed-use", "", "optional allowed_use override")
	notes := flag.String("notes", "", "optional review notes override")
	databaseURL := flag.String("database-url", os.Getenv("DATABASE_URL"), "PostgreSQL connection URL")
	flag.Parse()

	if strings.TrimSpace(*manifestPath) == "" || strings.TrimSpace(*actorID) == "" || strings.TrimSpace(*databaseURL) == "" {
		fatal("manifest, actor-id and database-url are required")
	}
	manifestBytes, err := os.ReadFile(*manifestPath)
	if err != nil {
		fatal("read manifest: %v", err)
	}
	manifest, err := application.ParseSourceManifest(manifestBytes)
	if err != nil {
		fatal("parse manifest: %v", err)
	}
	if *allowExternal {
		manifest.AllowExternalProcessing = true
	}
	if strings.TrimSpace(*status) != "" {
		manifest.ReviewStatus = knowledge.ReviewStatus(strings.TrimSpace(*status))
	}
	if strings.TrimSpace(*allowedUse) != "" {
		manifest.AllowedUse = strings.TrimSpace(*allowedUse)
	}
	if strings.TrimSpace(*notes) != "" {
		manifest.Notes = strings.TrimSpace(*notes)
	}
	if strings.TrimSpace(*reviewerID) != "" {
		value, parseErr := uuid.Parse(strings.TrimSpace(*reviewerID))
		if parseErr != nil {
			fatal("reviewer-id: %v", parseErr)
		}
		manifest.ReviewerID = &value
	}
	if strings.TrimSpace(*reviewedAt) != "" {
		value, parseErr := time.Parse(time.RFC3339, strings.TrimSpace(*reviewedAt))
		if parseErr != nil {
			fatal("reviewed-at: %v", parseErr)
		}
		value = value.UTC()
		manifest.ReviewedAt = &value
	}
	if strings.TrimSpace(*idempotencyKey) == "" {
		*idempotencyKey = "source-governance-" + manifest.SourceID + "-" + manifest.Revision
	}
	actorUUID, err := uuid.Parse(strings.TrimSpace(*actorID))
	if err != nil {
		fatal("actor-id: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := postgres.New(ctx, strings.TrimSpace(*databaseURL), 2, 0)
	if err != nil {
		fatal("connect database: %v", err)
	}
	defer store.Close()
	actor, err := store.FindUserByID(ctx, actorUUID)
	if err != nil {
		fatal("find actor: %v", err)
	}
	if actor.Role != "admin" {
		fatal("actor must be an admin")
	}
	service, err := application.NewSourceGovernanceService(store, platform.RealClock{}, platform.RandomIDs{})
	if err != nil {
		fatal("configure governance service: %v", err)
	}
	if err := service.Update(ctx, actor, manifest, *idempotencyKey); err != nil {
		fatal("update source governance: %v", err)
	}
	fmt.Printf("source governance synchronized: source=%s revision=%s external=%t status=%s\n", manifest.SourceID, manifest.Revision, manifest.AllowExternalProcessing, manifest.ReviewStatus)
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
