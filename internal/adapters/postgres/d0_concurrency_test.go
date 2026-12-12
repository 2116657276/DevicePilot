package postgres

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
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
	store, err := New(ctx, connection.String(), 22, 0)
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
			"DELETE FROM work_order_comments WHERE work_order_id IN (SELECT id FROM work_orders WHERE owner_id = $1)",
			"DELETE FROM work_order_repairs WHERE work_order_id IN (SELECT id FROM work_orders WHERE owner_id = $1)",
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
	for _, scenario := range []struct {
		name        string
		newFinishes bool
		cancelOld   bool
	}{
		{name: "old_completes_first"},
		{name: "new_completes_first", newFinishes: true},
		{name: "old_canceled", cancelOld: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			testDiagnosticTakeover(t, scenario.newFinishes, scenario.cancelOld)
		})
	}
}

func testDiagnosticTakeover(t *testing.T, newFinishesFirst, cancelOld bool) {
	t.Helper()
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
	startRequest := func(requestCtx context.Context, at time.Time, summary string) (chan struct{}, chan struct{}, chan result) {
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
			value, err := service.SendDiagnosticMessage(requestCtx, command)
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

	oldContext, cancelOldRequest := context.WithCancel(ctx)
	defer cancelOldRequest()
	oldEntered, oldResume, oldFinished := startRequest(oldContext, start, "old owner")
	oldToken := waitUntilClaimed(oldEntered, oldFinished)
	currentEntered, currentResume, currentFinished := startRequest(ctx, start.Add(121*time.Second), "current owner")
	currentToken := waitUntilClaimed(currentEntered, currentFinished)
	if currentToken == oldToken {
		t.Fatal("fixture did not transfer the claim")
	}
	var winner result
	if newFinishesFirst {
		close(currentResume)
		winner = <-currentFinished
	}
	if cancelOld {
		cancelOldRequest()
	} else {
		close(oldResume)
	}
	stale := <-oldFinished
	if !newFinishesFirst {
		if got := waitUntilClaimed(currentEntered, currentFinished); got != currentToken {
			t.Fatal("the old request changed the new holder's lease")
		}
		close(currentResume)
		winner = <-currentFinished
	}
	var messages, runs, auditEntries, idempotency, claims, drafts, citations int
	var resultOwner uuid.UUID
	if err := store.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM diagnostic_messages WHERE session_id = $1),
		(SELECT count(*) FROM agent_runs WHERE session_id = $1),
		(SELECT count(*) FROM audit_logs WHERE actor_id = $2),
		(SELECT count(*) FROM idempotency_records WHERE actor_id = $2),
		(SELECT count(*) FROM diagnostic_idempotency_claims WHERE actor_id = $2),
		(SELECT count(*) FROM work_orders WHERE owner_id = $2),
		(SELECT count(*) FROM retrieval_citations WHERE diagnostic_message_id IN (SELECT id FROM diagnostic_messages WHERE session_id = $1))`,
		sessionID, actor.ID).Scan(&messages, &runs, &auditEntries, &idempotency, &claims, &drafts, &citations); err != nil {
		t.Fatal(err)
	}
	history, err := store.GetDiagnosticSessionHistory(ctx, actor, sessionID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Pool.QueryRow(ctx, `SELECT (response_json->>'messageId')::uuid FROM idempotency_records
		WHERE actor_id = $1 AND idempotency_key = $2`, actor.ID, key).Scan(&resultOwner); err != nil {
		t.Fatal(err)
	}
	wantStale := domain.ErrIdempotencyInProgress
	if cancelOld {
		wantStale = context.Canceled
	}
	t.Logf("stale_error=%v current_error=%v current_response=%q messages=%d runs=%d audits=%d idempotency=%d claims=%d drafts=%d citations=%d",
		stale.err, winner.err, winner.Summary, messages, runs, auditEntries, idempotency, claims, drafts, citations)
	if !errors.Is(stale.err, wantStale) || winner.err != nil || winner.Summary != "current owner" ||
		messages != 1 || runs != 1 || auditEntries != 1 || idempotency != 1 || claims != 0 || drafts != 0 || citations != 0 ||
		resultOwner != winner.MessageID || len(history.Messages) != 1 || history.Messages[0].ID != winner.MessageID || history.Messages[0].Result.Summary != "current owner" {
		t.Fatal("only the current lease holder may commit the single diagnostic result")
	}

}

func TestPostgresDiagnosticClaimLeaseBoundaries(t *testing.T) {
	for _, scenario := range []struct {
		name    string
		elapsed time.Duration
		live    bool
	}{
		{"119s", 119 * time.Second, true},
		{"120s", 120 * time.Second, false},
		{"121s", 121 * time.Second, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx, store, actor, deviceID, start, _ := newConcurrencyFixture(t)
			sessionID := uuid.New()
			if _, err := store.Pool.Exec(ctx, `INSERT INTO diagnostic_sessions (id, device_id, owner_id, status, created_at, updated_at)
				VALUES ($1, $2, $3, 'active', $4, $4)`, sessionID, deviceID, actor.ID, start); err != nil {
				t.Fatal(err)
			}
			record := application.DiagnosticRecord{
				Actor: actor, SessionID: sessionID, DeviceID: deviceID, MessageID: uuid.New(), Content: "fixture",
				IdempotencyKey: "diagnostic-boundary", RequestHash: hashBytes([]byte("boundary")), CreatedAt: start,
				Result: diagnosis.Result{Summary: "boundary"},
				Audit:  audit.Entry{ID: uuid.New(), ActorID: actor.ID, ActorRole: actor.Role, ObjectType: "diagnostic_session", ObjectID: sessionID, Action: "send_message", DataVersion: "v1", CreatedAt: start},
			}
			claimDiagnosticRecord(t, ctx, store, &record, concurrencyClock{start})
			checkAt := concurrencyClock{start.Add(scenario.elapsed)}
			if scenario.live {
				if _, err := store.ClaimDiagnostic(ctx, actor, record.IdempotencyKey, record.RequestHash, checkAt); !errors.Is(err, domain.ErrIdempotencyInProgress) {
					t.Fatalf("still-live claim was not protected: %v", err)
				}
				changed := record
				changed.RequestHash = hashBytes([]byte("wrong digest"))
				if _, err := store.RecordDiagnostic(ctx, changed, checkAt); !errors.Is(err, domain.ErrIdempotencyInProgress) {
					t.Fatalf("write with different digest: %v", err)
				}
			}
			_, finishErr := store.RecordDiagnostic(ctx, record, checkAt)
			if scenario.live && finishErr != nil || !scenario.live && !errors.Is(finishErr, domain.ErrIdempotencyInProgress) {
				t.Fatalf("original holder at %v: %v", scenario.elapsed, finishErr)
			}
			if _, err := store.ClaimDiagnostic(ctx, actor, record.IdempotencyKey, hashBytes([]byte("wrong digest")), checkAt); !errors.Is(err, domain.ErrIdempotencyConflict) {
				t.Fatalf("same key with different digest: %v", err)
			}
			retry, err := store.ClaimDiagnostic(ctx, actor, record.IdempotencyKey, record.RequestHash, checkAt)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("elapsed=%s original_error=%v replay=%t new_token=%t", scenario.elapsed, finishErr, retry.Replay != nil, retry.Token != uuid.Nil && retry.Token != record.ClaimToken)
			if scenario.live && retry.Replay == nil || !scenario.live && (retry.Token == uuid.Nil || retry.Token == record.ClaimToken || retry.Replay != nil) {
				t.Fatal("unexpected replay or takeover at the lease boundary")
			}
		})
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

// Hold the business row until every contender is waiting in PostgreSQL, either
// on that row or on the idempotency lock taken by a request ahead of it.
func holdWorkOrderRow(t *testing.T, ctx context.Context, store *Store, id uuid.UUID) pgx.Tx {
	t.Helper()
	barrier, err := store.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = barrier.Rollback(context.Background()) })
	if _, err := barrier.Exec(ctx, "SELECT id FROM work_orders WHERE id = $1 FOR UPDATE", id); err != nil {
		t.Fatal(err)
	}
	return barrier
}

func releaseWorkOrderContenders(t *testing.T, ctx context.Context, store *Store, barrier pgx.Tx, applicationName string, attempts int) {
	t.Helper()
	for {
		var blocked, rowLocks int
		err := store.Pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE query LIKE '%FOR UPDATE OF wo%')
			FROM pg_stat_activity WHERE application_name = $1 AND wait_event_type = 'Lock'`, applicationName).Scan(&blocked, &rowLocks)
		if err != nil {
			t.Fatalf("observe concurrent lock barrier: %v", err)
		}
		if blocked == attempts {
			t.Logf("blocked=%d row_lock_queries=%d", blocked, rowLocks)
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("wanted %d database contenders, observed %d: %v", attempts, blocked, ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := barrier.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresSameKeyConcurrentDraftConfirmReplays(t *testing.T) {
	for _, scenario := range []struct {
		name     string
		attempts int
		wantErr  error
	}{
		{name: "same_intent_2", attempts: 2},
		{name: "same_intent_20", attempts: 20},
		{name: "changed_digest", attempts: 2, wantErr: domain.ErrIdempotencyConflict},
		{name: "different_key", attempts: 2, wantErr: domain.ErrAlreadyConsumed},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			testConcurrentConfirmation(t, scenario.attempts, scenario.wantErr)
		})
	}
}

func testConcurrentConfirmation(t *testing.T, attempts int, wantErr error) {
	t.Helper()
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
	barrier := holdWorkOrderRow(t, ctx, store, id)
	command := application.ConfirmDraftCommand{
		Actor: actor, WorkOrderID: id, DraftHash: "draft-hash", ConfirmationToken: token,
		IdempotencyKey: "same-confirm-key", RequestHash: hashBytes([]byte("same intent")), Now: now,
		Audit: audit.Entry{ActorID: actor.ID, ActorRole: actor.Role, ObjectType: "work_order", ObjectID: id, Action: "confirm", DataVersion: "v1", CreatedAt: now},
	}

	type result struct {
		command application.ConfirmDraftCommand
		order   workorder.WorkOrder
		replay  bool
		err     error
	}
	responses := make(chan result, attempts)
	for i := range attempts {
		attempt := command
		attempt.Audit.ID = uuid.New()
		switch wantErr {
		case domain.ErrIdempotencyConflict:
			attempt.RequestHash = hashBytes(fmt.Appendf(nil, "intent %d", i))
		case domain.ErrAlreadyConsumed:
			attempt.IdempotencyKey = fmt.Sprintf("distinct-confirm-key-%d", i)
		}
		go func() {
			order, replay, err := store.ConfirmDraft(ctx, attempt)
			responses <- result{attempt, order, replay, err}
		}()
	}
	releaseWorkOrderContenders(t, ctx, store, barrier, applicationName, attempts)
	var winner result
	var originals, replays, rejected int
	details := make([]result, 0, attempts)
	for range attempts {
		outcome := <-responses
		details = append(details, outcome)
		switch {
		case outcome.err != nil:
			if wantErr == nil || !errors.Is(outcome.err, wantErr) {
				t.Fatalf("unexpected confirm error: %v", outcome.err)
			}
			rejected++
		case outcome.replay:
			replays++
		default:
			originals++
			winner = outcome
		}
	}
	order, replay, replayErr := store.ConfirmDraft(ctx, winner.command)
	var events, audits, records, formalOrders int
	if err := store.Pool.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM work_order_events WHERE work_order_id = $1 AND type = 'work_order_created'),
		(SELECT count(*) FROM audit_logs WHERE object_id = $1),
		(SELECT count(*) FROM idempotency_records WHERE object_id = $1),
		(SELECT count(*) FROM work_orders WHERE owner_id = $2 AND number = $3 AND status = 'submitted' AND confirmation_consumed_at IS NOT NULL)`,
		id, actor.ID, order.Number).Scan(&events, &audits, &records, &formalOrders); err != nil {
		t.Fatal(err)
	}
	t.Logf("attempts=%d originals=%d replays=%d rejected=%d rejection=%v subsequent_replay=%t subsequent_error=%v formal_orders=%d events=%d audits=%d idempotency=%d",
		attempts, originals, replays, rejected, wantErr, replay, replayErr, formalOrders, events, audits, records)
	if originals != 1 || wantErr == nil && replays != attempts-1 || wantErr != nil && rejected != attempts-1 ||
		replayErr != nil || !replay || order.ID != id || order.Number == "" ||
		formalOrders != 1 || events != 1 || audits != 1 || records != 1 {
		t.Fatal("expected a single confirmation and one set of side effects")
	}
	for _, outcome := range details {
		if outcome.err == nil && (outcome.order.ID != id || outcome.order.Number != order.Number) {
			t.Fatalf("confirmation returned a different order or number: id=%s number=%q", outcome.order.ID, outcome.order.Number)
		}
	}
}
