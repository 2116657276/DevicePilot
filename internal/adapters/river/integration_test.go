package river

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/postgres"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
)

func TestRiverUniqueRevisionParseIntegration(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	ctx := context.Background()
	store, err := postgres.New(ctx, databaseURL, 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	client, err := New(Options{Pool: store.Pool, Handler: application.UnavailableKnowledgeRevisionHandler{}})
	if err != nil {
		t.Fatal(err)
	}
	args, err := application.NewParseRevisionArgs(uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	first, err := client.EnqueueKnowledgeRevisionParse(ctx, args)
	if err != nil {
		t.Fatal(err)
	}
	second, err := client.EnqueueKnowledgeRevisionParse(ctx, args)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == 0 || first.ID != second.ID || first.Kind != application.KnowledgeRevisionParseTaskKind {
		t.Fatalf("duplicate enqueue produced different tasks: first=%+v second=%+v", first, second)
	}
	defer func() {
		_, _ = store.Pool.Exec(ctx, `DELETE FROM river_job WHERE id = $1`, first.ID)
	}()
}
