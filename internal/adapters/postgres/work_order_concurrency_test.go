package postgres

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
)

func TestPostgresConcurrentWorkOrderMutationsReplay(t *testing.T) {
	for _, scenario := range []struct {
		name     string
		status   workorder.Status
		event    string
		business string
	}{
		{"assign", workorder.StatusSubmitted, "work_order_assigned", "SELECT count(*) FROM work_order_assignments WHERE work_order_id = $1"},
		{"transition", workorder.StatusAssigned, "work_order_status_changed", "SELECT count(*) FROM work_orders WHERE id = $1 AND status = 'processing'"},
		{"comment", workorder.StatusAssigned, "work_order_comment_added", "SELECT count(*) FROM work_order_comments WHERE work_order_id = $1 AND body = 'fixture comment'"},
		{"repair", workorder.StatusProcessing, "work_order_repair_result_recorded", "SELECT count(*) FROM work_order_repairs WHERE work_order_id = $1 AND actual_fault = 'fixture fault'"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx, store, actor, deviceID, now, name := newConcurrencyFixture(t)
			actor.Role = identity.RoleSupportAgent
			if _, err := store.Pool.Exec(ctx, "UPDATE users SET role = $1 WHERE id = $2", actor.Role, actor.ID); err != nil {
				t.Fatal(err)
			}
			technicianID := uuid.New()
			if scenario.name == "assign" {
				if _, err := store.Pool.Exec(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at)
					VALUES ($1, $2, 'integration', 'Fixture technician', 'technician', $3)`, technicianID, name+"-tech`example.test", now); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					if _, err := store.Pool.Exec(cleanup, "DELETE FROM work_order_assignments WHERE technician_id = $1", technicianID); err != nil {
						t.Errorf("clean fixture assignment: %v", err)
					}
					if _, err := store.Pool.Exec(cleanup, "DELETE FROM users WHERE id = $1", technicianID); err != nil {
						t.Errorf("clean fixture technician: %v", err)
					}
				})
			}
			id := uuid.New()
			if _, err := store.Pool.Exec(ctx, `INSERT INTO work_orders
				(id, device_id, owner_id, number, status, description, priority, draft_hash, confirmation_token_hash, confirmation_expires_at, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, 'fixture', 'normal', 'fixture', 'fixture', $6, $6, $6)`,
				id, deviceID, actor.ID, "fixture-"+id.String(), scenario.status, now); err != nil {
				t.Fatal(err)
			}
			const key = "work-order-mutation-key"
			hash := hashBytes([]byte(scenario.name))
			auditEntry := audit.Entry{ActorID: actor.ID, ActorRole: actor.Role, ObjectType: "work_order", ObjectID: id, Action: scenario.event, DataVersion: "v1", CreatedAt: now}
			type outcome struct {
				ref    string
				replay bool
				err    error
			}
			mutate := func() outcome {
				entry := auditEntry
				entry.ID = uuid.New()
				switch scenario.name {
				case "assign":
					value, replay, err := store.AssignWorkOrder(ctx, application.AssignWorkOrderCommand{
						Actor: actor, WorkOrderID: id, TechnicianID: technicianID, IdempotencyKey: key, RequestHash: hash, Now: now, Audit: entry,
					})
					ref := ""
					if value.AssignedTechnicianID != nil {
						ref = value.AssignedTechnicianID.String()
					}
					return outcome{ref, replay, err}
				case "transition":
					value, replay, err := store.TransitionWorkOrder(ctx, application.TransitionCommand{
						Actor: actor, WorkOrderID: id, ToStatus: workorder.StatusProcessing, IdempotencyKey: key, RequestHash: hash, Now: now, Audit: entry,
					})
					return outcome{string(value.Status), replay, err}
				case "comment":
					value, replay, err := store.CreateWorkOrderComment(ctx, application.CreateWorkOrderCommentCommand{
						Actor: actor, IdempotencyKey: key, RequestHash: hash, Now: now, Audit: entry,
						Comment: workorder.Comment{ID: uuid.New(), WorkOrderID: id, ActorID: actor.ID, Visibility: "customer", Body: "fixture comment", CreatedAt: now},
					})
					return outcome{value.ID.String(), replay, err}
				case "repair":
					value, replay, err := store.SaveWorkOrderRepairResult(ctx, application.SaveWorkOrderRepairResultCommand{
						Actor: actor, IdempotencyKey: key, RequestHash: hash, Now: now, Audit: entry,
						Result: workorder.RepairResult{WorkOrderID: id, ActualFault: "fixture fault", Resolution: "fixture repair", Verification: "fixture verified", PartsUsed: "fixture parts", RecordedBy: actor.ID, RecordedAt: now},
					})
					return outcome{value.ActualFault, replay, err}
				default:
					return outcome{err: fmt.Errorf("unknown fixture operation %q", scenario.name)}
				}
			}

			barrier := holdWorkOrderRow(t, ctx, store, id)
			responses := make(chan outcome, 2)
			for range 2 {
				go func() { responses <- mutate() }()
			}
			releaseWorkOrderContenders(t, ctx, store, barrier, name, 2)
			first, second := <-responses, <-responses
			var changes, events, audits, records int
			if err := store.Pool.QueryRow(ctx, scenario.business, id).Scan(&changes); err != nil {
				t.Fatal(err)
			}
			if err := store.Pool.QueryRow(ctx, `SELECT
				(SELECT count(*) FROM work_order_events WHERE work_order_id = $1 AND type = $2),
				(SELECT count(*) FROM audit_logs WHERE object_id = $1),
				(SELECT count(*) FROM idempotency_records WHERE object_id = $1)`, id, scenario.event).Scan(&events, &audits, &records); err != nil {
				t.Fatal(err)
			}
			t.Logf("operation=%s replays=(%t,%t) errors=(%v,%v) changes=%d events=%d audits=%d idempotency=%d", scenario.name, first.replay, second.replay, first.err, second.err, changes, events, audits, records)
			if first.err != nil || second.err != nil || first.replay == second.replay ||
				first.ref == "" || first.ref == uuid.Nil.String() || first.ref != second.ref ||
				changes != 1 || events != 1 || audits != 1 || records != 1 {
				t.Fatal("concurrent mutations should replay the original outcome with one set of side effects")
			}
		})
	}
}
