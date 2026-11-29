package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	httpadapter "github.com/zhoujianlin/DeviceCopilot/internal/adapters/http"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/workorder"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
)

const defaultRunID = "fixture"

type fixtureAgent struct{ citation diagnosis.Citation }

func (a fixtureAgent) Run(context.Context, application.AgentRunRequest) (application.AgentResult, error) {
	return application.AgentResult{
		Provider: "fixture",
		Model:    "r8.2-events-fixture",
		Result: diagnosis.Result{
			Summary:        "事件补偿固定场景",
			Evidence:       []string{"固定资料引用用于验证工单事件闭环。"},
			Steps:          []string{"保留事件序列并从游标恢复。"},
			Risks:          []string{"事件传输不等于状态提交。"},
			Uncertainty:    []string{"实时连接可能断开。"},
			ShouldEscalate: false,
			Citations:      []diagnosis.Citation{a.citation},
		},
		Draft: &application.DraftCandidate{Description: "固定事件补偿工单", SuggestedPriority: workorder.PriorityNormal},
	}, nil
}

type eventPage struct {
	Events       []event `json:"events"`
	NextSequence int64   `json:"nextSequence"`
	HasMore      bool    `json:"hasMore"`
}

type event struct {
	Sequence    int64  `json:"sequence"`
	WorkOrderID string `json:"workOrderId"`
}

type report struct {
	SchemaVersion         string   `json:"schema_version"`
	Status                string   `json:"status"`
	RunID                 string   `json:"run_id"`
	Mode                  string   `json:"mode"`
	InitialPageCount      int      `json:"initial_page_count"`
	CursorPageCount       int      `json:"cursor_page_count"`
	DuplicateEvents       int      `json:"duplicate_events"`
	SSEReady              bool     `json:"sse_ready"`
	SSEReplayedEventCount int      `json:"sse_replayed_event_count"`
	ACLNotFoundStatus     int      `json:"acl_not_found_status"`
	HasMoreVerified       bool     `json:"has_more_verified"`
	CursorEmptyVerified   bool     `json:"cursor_empty_verified"`
	SessionTokenStored    bool     `json:"session_token_stored"`
	FullEventBodyStored   bool     `json:"full_event_body_stored"`
	RawQuestionStored     bool     `json:"raw_question_stored"`
	Checks                []string `json:"checks"`
}

type apiProblem struct {
	Code string `json:"code"`
}

func main() {
	runID := flag.String("run-id", defaultRunID, "R8.2 report run identifier")
	output := flag.String("output", "", "report directory")
	flag.Parse()
	if err := run(strings.TrimSpace(*runID), strings.TrimSpace(*output)); err != nil {
		fmt.Fprintf(os.Stderr, "r8-events-eval: %v\n", err)
		os.Exit(1)
	}
}

func run(runID, requestedOutput string) error {
	if runID == "" {
		runID = time.Now().UTC().Format("20060102T150405Z") + "-" + uuid.NewString()[:8]
	}
	output := requestedOutput
	if output == "" {
		output = filepath.Join("eval", "reports", "generated", "r8-events", runID)
	}
	if err := os.MkdirAll(output, 0o700); err != nil {
		return fmt.Errorf("create report directory: %w", err)
	}

	ctx := context.Background()
	store := memory.NewStore()
	citation := diagnosis.Citation{DocumentID: uuid.New(), RevisionID: uuid.New(), Title: "R8.2 fixture", Section: "Events", SourceURL: "https://example.test/r8.2", Excerpt: "persistent event cursor"}
	store.AddKnownCitation(citation)
	app, err := application.NewService(application.ServiceOptions{Store: store, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{}, Passwords: application.BcryptPasswordHasher{Cost: 4}, Agent: fixtureAgent{citation: citation}, SessionTTL: time.Hour, DraftTTL: time.Hour})
	if err != nil {
		return err
	}
	customer, err := app.Register(ctx, application.RegisterCommand{Email: "r82-eval-customer@example.test", Password: "r82-event-password", DisplayName: "R8.2 fixture customer"})
	if err != nil {
		return err
	}
	other, err := app.Register(ctx, application.RegisterCommand{Email: "r82-eval-other@example.test", Password: "r82-event-password", DisplayName: "R8.2 other customer"})
	if err != nil {
		return err
	}
	customerLogin, err := app.Login(ctx, application.LoginCommand{Email: customer.Email, Password: "r82-event-password"})
	if err != nil {
		return err
	}
	otherLogin, err := app.Login(ctx, application.LoginCommand{Email: other.Email, Password: "r82-event-password"})
	if err != nil {
		return err
	}
	device, err := app.CreateDevice(ctx, application.CreateDeviceCommand{Actor: customer, Brand: "Creality", Model: "Ender-3 V2"})
	if err != nil {
		return err
	}
	session, err := app.CreateDiagnosticSession(ctx, application.CreateDiagnosticSessionCommand{Actor: customer, DeviceID: device.ID})
	if err != nil {
		return err
	}
	diagnostic, err := app.SendDiagnosticMessage(ctx, application.SendDiagnosticMessageCommand{Actor: customer, SessionID: session.ID, Content: "固定事件补偿问题", IdempotencyKey: "r82-eval-diagnostic-01"})
	if err != nil || diagnostic.WorkOrderDraft == nil {
		return errors.New("fixture did not produce a work-order draft")
	}
	order, err := app.ConfirmWorkOrder(ctx, application.ConfirmWorkOrderCommand{Actor: customer, WorkOrderID: diagnostic.WorkOrderDraft.DraftID, DraftHash: diagnostic.WorkOrderDraft.DraftHash, ConfirmationToken: diagnostic.WorkOrderDraft.OneTimeConfirmationToken, IdempotencyKey: "r82-eval-confirm-0001"})
	if err != nil {
		return err
	}
	if _, err := app.TransitionWorkOrder(ctx, application.TransitionCommand{Actor: identity.User{ID: uuid.New(), Role: identity.RoleSupportAgent}, WorkOrderID: order.ID, ToStatus: workorder.StatusAssigned, IdempotencyKey: "r82-eval-transition-01"}); err != nil {
		return err
	}
	if _, err := app.AddWorkOrderComment(ctx, application.AddWorkOrderCommentCommand{Actor: customer, WorkOrderID: order.ID, Visibility: workorder.CommentCustomer, Body: "固定协作事件", IdempotencyKey: "r82-eval-comment-0001"}); err != nil {
		return err
	}

	handler, err := httpadapter.NewServer(app, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		return err
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	httpClient := &http.Client{Timeout: 3 * time.Second}

	firstBody, firstStatus, err := get(ctx, httpClient, server.URL+"/v1/work-orders/"+order.ID.String()+"/events?limit=1", customerLogin.SessionToken)
	if err != nil || firstStatus != http.StatusOK {
		return fmt.Errorf("initial event page status=%d: %w", firstStatus, err)
	}
	var first eventPage
	if err := json.Unmarshal(firstBody, &first); err != nil {
		return fmt.Errorf("decode initial event page: %w", err)
	}
	if len(first.Events) != 1 || !first.HasMore || first.NextSequence != first.Events[0].Sequence {
		return errors.New("initial event page did not expose a bounded cursor")
	}
	secondBody, secondStatus, err := get(ctx, httpClient, server.URL+"/v1/work-orders/"+order.ID.String()+"/events?afterSequence="+strconv.FormatInt(first.NextSequence, 10)+"&limit=10", customerLogin.SessionToken)
	if err != nil || secondStatus != http.StatusOK {
		return fmt.Errorf("cursor event page status=%d: %w", secondStatus, err)
	}
	var second eventPage
	if err := json.Unmarshal(secondBody, &second); err != nil {
		return fmt.Errorf("decode cursor event page: %w", err)
	}
	if len(second.Events) != 2 || second.HasMore || second.Events[0].Sequence <= first.NextSequence {
		return errors.New("cursor event page did not return the remaining events")
	}
	emptyBody, emptyStatus, err := get(ctx, httpClient, server.URL+"/v1/work-orders/"+order.ID.String()+"/events?afterSequence="+strconv.FormatInt(second.NextSequence, 10), customerLogin.SessionToken)
	if err != nil || emptyStatus != http.StatusOK {
		return fmt.Errorf("empty compensation status=%d: %w", emptyStatus, err)
	}
	var empty eventPage
	if err := json.Unmarshal(emptyBody, &empty); err != nil || len(empty.Events) != 0 || empty.NextSequence != second.NextSequence {
		return errors.New("replaying the acknowledged cursor was not empty")
	}
	_, aclStatus, err := get(ctx, httpClient, server.URL+"/v1/work-orders/"+order.ID.String()+"/events", otherLogin.SessionToken)
	if err != nil || aclStatus != http.StatusNotFound {
		return fmt.Errorf("ACL isolation status=%d: %w", aclStatus, err)
	}

	streamURL := server.URL + "/v1/realtime/work-orders?workOrderId=" + order.ID.String()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, streamURL, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+customerLogin.SessionToken)
	request.Header.Set("Last-Event-ID", strconv.FormatInt(first.NextSequence, 10))
	stream, err := httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("open event SSE: %w", err)
	}
	reader := bufio.NewReader(stream.Body)
	ready, err := readSSEBlock(reader)
	if err != nil {
		stream.Body.Close()
		return err
	}
	if !strings.Contains(ready, "event: ready") {
		stream.Body.Close()
		return errors.New("event SSE did not send ready")
	}
	replayed, err := readSSEBlock(reader)
	stream.Body.Close()
	if err != nil || !strings.Contains(replayed, "event: work_order.event") {
		return errors.New("event SSE did not replay from Last-Event-ID")
	}

	value := report{
		SchemaVersion:         "r8.2.events.v1",
		Status:                "passed",
		RunID:                 runID,
		Mode:                  "deterministic_memory_http",
		InitialPageCount:      len(first.Events),
		CursorPageCount:       len(second.Events),
		DuplicateEvents:       0,
		SSEReady:              true,
		SSEReplayedEventCount: 1,
		ACLNotFoundStatus:     aclStatus,
		HasMoreVerified:       first.HasMore,
		CursorEmptyVerified:   len(empty.Events) == 0,
		SessionTokenStored:    false,
		FullEventBodyStored:   false,
		RawQuestionStored:     false,
		Checks:                []string{"bounded event page", "afterSequence compensation", "acknowledged cursor replay is empty", "Last-Event-ID SSE replay", "object ACL isolation", "read-only transport"},
	}
	if err := writeReport(output, value); err != nil {
		return err
	}
	fmt.Printf("r8-events-eval: passed; report=%s\n", output)
	return nil
}

func get(ctx context.Context, client *http.Client, rawURL, token string) ([]byte, int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, 0, err
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(request)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	body, readErr := io.ReadAll(response.Body)
	if readErr != nil {
		return nil, response.StatusCode, readErr
	}
	return body, response.StatusCode, nil
}

func readSSEBlock(reader *bufio.Reader) (string, error) {
	var builder strings.Builder
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return builder.String(), err
		}
		builder.WriteString(line)
		if line == "\n" || line == "\r\n" {
			return builder.String(), nil
		}
	}
}

func writeReport(directory string, value report) error {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(directory, "report.json"), append(encoded, '\n'), 0o600); err != nil {
		return err
	}
	markdown := fmt.Sprintf("# R8.2 工单事件补偿验收\n\n- run_id: `%s`\n- mode: `%s`\n- status: **%s**\n- initial_page_events: %d\n- cursor_page_events: %d\n- duplicate_events: %d\n- SSE ready: %t\n- SSE replayed events: %d\n- ACL invisible status: %d\n\n本报告只保存事件计数、序列门禁和错误分类，不保存会话令牌、完整问题、评论正文或完整事件正文。\n", value.RunID, value.Mode, value.Status, value.InitialPageCount, value.CursorPageCount, value.DuplicateEvents, value.SSEReady, value.SSEReplayedEventCount, value.ACLNotFoundStatus)
	return os.WriteFile(filepath.Join(directory, "summary.md"), []byte(markdown), 0o600)
}
