package postgres

import (
	"context"
	"crypto/sha256"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
	"github.com/2116657276/DevicePilot/internal/platform"
)

func newConcurrencyFixture(t *testing.T) (context.Context, *Store, identity.User, uuid.UUID, time.Time, string) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL is not configured")
	}
	connection, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("invalid integration database URL")
	}
	name := "devicepilot-d0-" + uuid.NewString()
	query := connection.Query()
	query.Set("application_name", name)
	connection.RawQuery = query.Encode()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	store, err := New(ctx, connection.String(), 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)

	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	actor := identity.User{ID: uuid.New(), Role: identity.RoleCustomer, CreatedAt: now}
	deviceID := uuid.New()
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, statement := range []string{
			"DELETE FROM idempotency_records WHERE actor_id = $1",
			"DELETE FROM audit_logs WHERE actor_id = $1",
			"DELETE FROM work_order_events WHERE actor_id = $1",
			"DELETE FROM work_orders WHERE owner_id = $1",
			"DELETE FROM agent_runs WHERE actor_id = $1",
			"DELETE FROM diagnostic_messages WHERE actor_id = $1",
			"DELETE FROM diagnostic_sessions WHERE owner_id = $1",
			"DELETE FROM devices WHERE owner_id = $1",
			"DELETE FROM users WHERE id = $1",
		} {
			if _, err := store.Pool.Exec(cleanup, statement, actor.ID); err != nil {
				t.Errorf("clean fixture: %v", err)
			}
		}
	})
	if _, err := store.Pool.Exec(ctx, "INSERT INTO users (id, email, password_hash, display_name, role, created_at) VALUES ($1, $2, 'integration', 'D0 fixture', $3, $4)", actor.ID, name+"@example.test", actor.Role, now); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(ctx, "INSERT INTO devices (id, owner_id, brand, model, serial_number, notes, created_at) VALUES ($1, $2, 'Creality', 'Ender-3 V2', $3, '', $4)", deviceID, actor.ID, name, now); err != nil {
		t.Fatal(err)
	}
	return ctx, store, actor, deviceID, now, name
}

func TestPostgresExpiredDiagnosticClaimCannotCommit(t *testing.T) {
	ctx, store, actor, deviceID, start, _ := newConcurrencyFixture(t)
	sessionID := uuid.New()
	if _, err := store.Pool.Exec(ctx, "INSERT INTO diagnostic_sessions (id, device_id, owner_id, status, created_at, updated_at) VALUES ($1, $2, $3, 'active', $4, $4)", sessionID, deviceID, actor.ID, start); err != nil {
		t.Fatal(err)
	}

	const key = "expired-diagnostic-claim"
	command := application.SendDiagnosticMessageCommand{
		Actor: actor, SessionID: sessionID, Content: "Explain the status indicator", IdempotencyKey: key,
	}
	type result struct {
		diagnosis.Result
		err error
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	startRequest := func(at time.Time, summary string) (chan struct{}, chan struct{}, chan result) {
		entered, resume := make(chan struct{}), make(chan struct{})
		service, err := application.NewService(application.ServiceOptions{
			Store: store, Clock: concurrencyClock{at}, IDs: platform.RandomIDs{},
			Tokens: application.RandomTokenIssuer{}, Passwords: application.BcryptPasswordHasher{},
			Agent: concurrencyAgent{entered: entered, resume: resume, summary: summary},
		})
		if err != nil {
			t.Fatal(err)
		}
		finished := make(chan result, 1)
		go func() {
			value, err := service.SendDiagnosticMessage(ctx, command)
			finished <- result{Result: value, err: err}
		}()
		return entered, resume, finished
	}
	waitUntilClaimed := func(entered <-chan struct{}, finished <-chan result) uuid.UUID {
		t.Helper()
		select {
		case <-entered:
		case finished := <-finished:
			t.Fatalf("diagnosis returned before the controlled Agent: %v", finished.err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		var token uuid.UUID
		if err := store.Pool.QueryRow(ctx, "SELECT claim_token FROM diagnostic_idempotency_claims WHERE actor_id = $1 AND idempotency_key = $2", actor.ID, key).Scan(&token); err != nil {
			t.Fatal(err)
		}
		return token
	}

	oldEntered, oldResume, oldFinished := startRequest(start, "old owner")
	oldToken := waitUntilClaimed(oldEntered, oldFinished)
	currentEntered, currentResume, currentFinished := startRequest(start.Add(121*time.Second), "current owner")
	currentToken := waitUntilClaimed(currentEntered, currentFinished)
	if currentToken == oldToken {
		t.Fatal("fixture did not transfer the claim")
	}
	close(oldResume)
	stale := <-oldFinished
	close(currentResume)
	winner := <-currentFinished
	var messages, runs, auditEntries, idempotency int
	if err := store.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM diagnostic_messages WHERE session_id = $1),
		(SELECT count(*) FROM agent_runs WHERE session_id = $1),
		(SELECT count(*) FROM audit_logs WHERE actor_id = $2),
		(SELECT count(*) FROM idempotency_records WHERE actor_id = $2)`, sessionID, actor.ID).Scan(&messages, &runs, &auditEntries, &idempotency); err != nil {
		t.Fatal(err)
	}
	history, err := store.GetDiagnosticSessionHistory(ctx, actor, sessionID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("stale_error=%v current_error=%v current_response=%q messages=%d runs=%d audits=%d idempotency=%d",
		stale.err, winner.err, winner.Summary, messages, runs, auditEntries, idempotency)
	if stale.err == nil || winner.err != nil || winner.Summary != "current owner" ||
		messages != 1 || runs != 1 || auditEntries != 1 || idempotency != 1 ||
		len(history.Messages) != 1 || history.Messages[0].ID != winner.MessageID || history.Messages[0].Result.Summary != "current owner" {
		t.Fatal("only the current lease holder may commit the single diagnostic result")
	}
}

type concurrencyClock struct{ at time.Time }

func (c concurrencyClock) Now() time.Time { return c.at }

type concurrencyAgent struct {
	entered chan<- struct{}
	resume  <-chan struct{}
	summary string
}

func (a concurrencyAgent) Run(ctx context.Context, _ application.AgentRunRequest) (application.AgentResult, error) {
	close(a.entered)
	select {
	case <-a.resume:
		return application.AgentResult{Result: diagnosis.Result{
			Summary: a.summary, Steps: []string{"Ask for a human review."},
			ShouldEscalate: true, HandoffReason: "fixture",
		}}, nil
	case <-ctx.Done():
		return application.AgentResult{}, ctx.Err()
	}
}

func TestPostgresSameKeyConcurrentDraftConfirmReplays(t *testing.T) {
	ctx, store, actor, deviceID, now, applicationName := newConcurrencyFixture(t)
	id := uuid.New()
	const token = "synthetic-confirmation-token"
	tokenHash := sha256.Sum256([]byte(token))
	_, err := store.Pool.Exec(ctx, `INSERT INTO work_orders (
		id, device_id, owner_id, status, description, priority, draft_hash,
		confirmation_token_hash, confirmation_expires_at, created_at, updated_at
	) VALUES ($1, $2, $3, 'draft', 'fixture', 'normal', 'draft-hash', $4, $5, $6, $6)`,
		id, deviceID, actor.ID, tokenHash[:], now.Add(time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	barrier, err := store.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer barrier.Rollback(context.Background())
	if _, err := barrier.Exec(ctx, "SELECT id FROM work_orders WHERE id = $1 FOR UPDATE", id); err != nil {
		t.Fatal(err)
	}
	command := application.ConfirmDraftCommand{
		Actor: actor, WorkOrderID: id, DraftHash: "draft-hash", ConfirmationToken: token,
		IdempotencyKey: "same-confirm-key", RequestHash: hashBytes([]byte("same intent")), Now: now,
		Audit: audit.Entry{ActorID: actor.ID, ActorRole: actor.Role, ObjectType: "work_order", ObjectID: id, Action: "confirm", DataVersion: "v1", CreatedAt: now},
	}

	type result struct {
		order  workorder.WorkOrder
		replay bool
		err    error
	}
	responses := make(chan result, 2)
	for range 2 {
		attempt := command
		attempt.Audit.ID = uuid.New()
		go func() {
			order, replay, err := store.ConfirmDraft(ctx, attempt)
			responses <- result{order, replay, err}
		}()
	}
	var blocked, rowLockQueries int
	for {
		err := store.Pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE query LIKE '%FOR UPDATE OF wo%')
			FROM pg_stat_activity WHERE application_name = $1 AND wait_event_type = 'Lock'`, applicationName).Scan(&blocked, &rowLockQueries)
		if err != nil {
			t.Fatalf("observe concurrent lock barrier: %v", err)
		}
		if blocked == 2 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("both confirmation requests did not reach the lock barrier")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := barrier.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	first, second := <-responses, <-responses
	order, replay, replayErr := store.ConfirmDraft(ctx, command)
	var events, audits, records int
	if err := store.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM work_order_events WHERE work_order_id = $1),
		(SELECT count(*) FROM audit_logs WHERE object_id = $1),
		(SELECT count(*) FROM idempotency_records WHERE object_id = $1)`, id).Scan(&events, &audits, &records); err != nil {
		t.Fatal(err)
	}
	t.Logf("blocked=%d row_lock_queries=%d errors=(%v,%v) subsequent_replay=%t subsequent_error=%v events=%d audits=%d idempotency=%d",
		blocked, rowLockQueries, first.err, second.err, replay, replayErr, events, audits, records)
	if first.err != nil || second.err != nil || first.replay == second.replay ||
		replayErr != nil || !replay || order.ID != id || order.Number == "" ||
		first.order.ID != id || second.order.ID != id || first.order.Number != order.Number || second.order.Number != order.Number ||
		events != 1 || audits != 1 || records != 1 {
		t.Fatal("same-key concurrent confirmations must return a single work order with one set of side effects")
	}
}
