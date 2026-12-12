package river

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/adapters/ai"
	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	"github.com/2116657276/DevicePilot/internal/application"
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

// This scenario owns both queues so its workers cannot claim another test's jobs.
func TestRiverSplitQueuesDrainAndRestart(t *testing.T) {
	if os.Getenv("TEST_RIVER_QUEUE_SPLIT") != "1" {
		t.Skip("TEST_RIVER_QUEUE_SPLIT=1 requires a dedicated, empty River database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	store, err := postgres.New(ctx, os.Getenv("TEST_DATABASE_URL"), 6, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var jobs int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM river_job`).Scan(&jobs); err != nil || jobs != 0 {
		t.Fatalf("test requires an empty River database: rows=%d err=%v", jobs, err)
	}

	// Use the real Go HTTP adapter to exercise parser error mapping under River.
	statuses := make(chan int, 2)
	parserServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case status := <-statuses:
			w.WriteHeader(status)
		case <-ctx.Done():
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer parserServer.Close()
	parser, err := ai.NewDocumentParser(ai.DocumentParserOptions{BaseURL: parserServer.URL, SharedSecret: "test-only", Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}

	firstArgs, _ := application.NewParseRevisionArgs(uuid.New())
	nextArgs, _ := application.NewParseRevisionArgs(uuid.New())
	invalidArgs, _ := application.NewParseRevisionArgs(uuid.New())
	attachmentArgs, _ := application.NewProcessAttachmentArgs(uuid.New())
	firstStarted, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	releaseFirst := func() { releaseOnce.Do(func() { close(release) }) }
	nextStarted := make(chan struct{}, 2)
	attachmentStarted := make(chan struct{}, 1)
	options := Options{
		Pool: store.Pool, MaxWorkers: 2, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Handler: application.KnowledgeRevisionJobHandlerFunc(func(ctx context.Context, args application.ParseRevisionArgs) error {
			if args == firstArgs {
				close(firstStarted)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if args == nextArgs {
				nextStarted <- struct{}{}
			}
			_, err := parser.Parse(ctx, application.DocumentParseRequest{
				RevisionID: args.RevisionID, Language: "en", FileMediaType: "application/pdf",
				ParserVersion: "docling-v2", ObjectURL: "http://127.0.0.1/object",
				ContentSHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			})
			return err
		}),
		AttachmentHandler: application.AttachmentJobHandlerFunc(func(_ context.Context, _ application.ProcessAttachmentArgs) error {
			attachmentStarted <- struct{}{}
			return nil
		}),
	}
	queue, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	first, err := queue.EnqueueKnowledgeRevisionParse(ctx, firstArgs)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := store.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	next, err := queue.EnqueueKnowledgeRevisionParseTx(ctx, tx, nextArgs)
	if err != nil {
		t.Fatal(err)
	}
	var txQueue string
	if err := tx.QueryRow(ctx, `SELECT queue FROM river_job WHERE id = $1`, next.ID).Scan(&txQueue); err != nil || txQueue != QueueKnowledgeParse {
		t.Fatalf("transactional parse queue = %q, err = %v", txQueue, err)
	}
	var visible bool
	if err := store.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM river_job WHERE id = $1)`, next.ID).Scan(&visible); err != nil || visible {
		t.Fatalf("uncommitted job visible = %v, err = %v", visible, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	attachment, err := queue.EnqueueAttachmentProcess(ctx, attachmentArgs)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = store.Pool.Exec(context.Background(), `DELETE FROM river_job WHERE id = ANY($1)`, []int64{first.ID, next.ID, attachment.ID})
	}()

	assertState := func(id int64, wantQueue, wantState string, wantAttempt int) {
		t.Helper()
		for {
			var queue, state string
			var attempt int
			err := store.Pool.QueryRow(ctx, `SELECT queue, state, attempt FROM river_job WHERE id = $1`, id).Scan(&queue, &state, &attempt)
			if err != nil {
				t.Fatal(err)
			}
			if queue != wantQueue {
				t.Fatalf("job %d queue = %q, want %q", id, queue, wantQueue)
			}
			if state == wantState && attempt == wantAttempt {
				return
			}
			select {
			case <-time.After(20 * time.Millisecond):
			case <-ctx.Done():
				t.Fatalf("job %d = %s attempt %d, want %s attempt %d", id, state, attempt, wantState, wantAttempt)
			}
		}
	}
	await := func(signal <-chan struct{}, label string) {
		t.Helper()
		select {
		case <-signal:
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %s", label)
		}
	}
	stop := func(queue *Client) {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer stopCancel()
		if err := queue.Stop(stopCtx); err != nil {
			t.Errorf("stop River: %v", err)
		}
	}
	workerCtx, stopFetching := context.WithCancel(context.Background())
	defer stopFetching()
	if err := queue.Start(workerCtx); err != nil {
		t.Fatal(err)
	}
	defer stop(queue)
	defer releaseFirst()
	await(firstStarted, "first parse")
	await(attachmentStarted, "attachment while parse is blocked")
	assertState(attachment.ID, "default", "completed", 1)
	assertState(first.ID, QueueKnowledgeParse, "running", 1)
	assertState(next.ID, QueueKnowledgeParse, "available", 0)
	t.Log("blocked parse retained one running slot; default attachment completed; second parse stayed available")

	stopFetching()
	select {
	case <-queue.Stopped():
		t.Fatal("River stopped before the in-flight parse returned")
	case <-time.After(150 * time.Millisecond):
	}
	releaseFirst()
	await(queue.Stopped(), "graceful shutdown")
	assertState(first.ID, QueueKnowledgeParse, "completed", 1)
	assertState(next.ID, QueueKnowledgeParse, "available", 0)
	t.Log("graceful stop completed the in-flight parse and left the pending job available")

	replacement, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	defer stop(replacement)
	statuses <- http.StatusServiceUnavailable
	if err := replacement.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	await(nextStarted, "pending parse following restart")
	await(nextStarted, "same parse after automatic retry")
	assertState(next.ID, QueueKnowledgeParse, "running", 2)
	var recordedError string
	if err := store.Pool.QueryRow(ctx, `SELECT errors[1]->>'error' FROM river_job WHERE id = $1`, next.ID).Scan(&recordedError); err != nil || !strings.Contains(recordedError, "dependency") {
		t.Fatalf("first attempt error = %q, err = %v", recordedError, err)
	}
	statuses <- http.StatusRequestEntityTooLarge
	assertState(next.ID, QueueKnowledgeParse, "cancelled", 2)
	t.Log("replacement consumed same pending job; 503 was retryable and retry HTTP 413 cancelled it")

	statuses <- http.StatusUnprocessableEntity
	invalid, err := replacement.EnqueueKnowledgeRevisionParse(ctx, invalidArgs)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := store.Pool.Exec(context.Background(), `DELETE FROM river_job WHERE id = $1`, invalid.ID); err != nil {
			t.Errorf("clean up invalid test job: %v", err)
		}
	}()
	assertState(invalid.ID, QueueKnowledgeParse, "cancelled", 1)
	t.Log("HTTP 422 cancelled on the first attempt")
}
