package application_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	. "github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

func TestDiagnosticOutcomeOwnershipIdempotencyAndAdminAggregation(t *testing.T) {
	service, _, user := newTestService(t, fixedAgent{result: handoffTestResult()})
	device, err := service.CreateDevice(context.Background(), CreateDeviceCommand{Actor: user, Brand: "Voron", Model: "V2.4"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := service.CreateDiagnosticSession(context.Background(), CreateDiagnosticSessionCommand{Actor: user, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "需要人工确认", IdempotencyKey: "outcome-message-0001"})
	if err != nil {
		t.Fatal(err)
	}
	if result.MessageID == uuid.Nil || len(result.ResultHash) != 64 {
		t.Fatalf("persisted result identity = %#v", result)
	}
	feedback, err := service.SubmitDiagnosticOutcome(context.Background(), user, result.MessageID, diagnosis.OutcomeResolved)
	if err != nil || feedback.ResultHash != result.ResultHash || feedback.Outcome != diagnosis.OutcomeResolved {
		t.Fatalf("feedback = %#v, %v", feedback, err)
	}
	replayed, err := service.SubmitDiagnosticOutcome(context.Background(), user, result.MessageID, diagnosis.OutcomeResolved)
	if err != nil || replayed.ResultHash != feedback.ResultHash || replayed.Outcome != feedback.Outcome {
		t.Fatalf("idempotent feedback = %#v, %v", replayed, err)
	}
	if _, err := service.SubmitDiagnosticOutcome(context.Background(), identityWithoutAccess(), result.MessageID, diagnosis.OutcomeNeedsHandoff); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("foreign feedback error = %v", err)
	}
	secondResult, err := service.SendDiagnosticMessage(context.Background(), SendDiagnosticMessageCommand{Actor: user, SessionID: session.ID, Content: "仍然需要人工确认", IdempotencyKey: "outcome-message-0002"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SubmitDiagnosticOutcome(context.Background(), user, secondResult.MessageID, diagnosis.OutcomeNeedsHandoff); err != nil {
		t.Fatal(err)
	}
	history, err := service.GetDiagnosticSessionHistory(context.Background(), user, session.ID, 0, 10)
	if err != nil || len(history.Messages) != 2 || history.Messages[0].Outcome == nil || history.Messages[0].Outcome.Outcome != diagnosis.OutcomeResolved || history.Messages[1].Outcome == nil || history.Messages[1].Outcome.Outcome != diagnosis.OutcomeNeedsHandoff {
		t.Fatalf("history feedback = %#v, %v", history, err)
	}
	summary, err := service.GetDiagnosticOutcomeSummary(context.Background(), identity.User{ID: uuid.New(), Role: identity.RoleAdmin})
	if err != nil || summary.TotalCount != 2 || summary.ResolvedCount != 1 || summary.NeedsHandoffCount != 1 || summary.ReviewCandidateCount != 1 || !summary.Observational || len(summary.Buckets) != 2 {
		t.Fatalf("outcome summary = %#v, %v", summary, err)
	}
}

func identityWithoutAccess() identity.User {
	return identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
}
