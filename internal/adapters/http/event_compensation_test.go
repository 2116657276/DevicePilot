package httpadapter

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/workorder"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
)

func TestHTTPWorkOrderEventCompensationUsesCursorSSEAndACL(t *testing.T) {
	store := memory.NewStore()
	citation := diagnosis.Citation{
		DocumentID: uuid.MustParse("00000000-0000-0000-0000-000000000301"),
		RevisionID: uuid.MustParse("00000000-0000-0000-0000-000000000302"),
		Title:      "R8.2 事件补偿资料",
		Section:    "Safety",
		SourceURL:  "https://docs.example.test/r8.2-events",
		Excerpt:    "Use a persistent event cursor.",
	}
	store.AddKnownCitation(citation)
	passwords := application.BcryptPasswordHasher{Cost: 4}
	app, err := application.NewService(application.ServiceOptions{
		Store:      store,
		Clock:      platform.RealClock{},
		IDs:        platform.RandomIDs{},
		Tokens:     application.RandomTokenIssuer{},
		Passwords:  passwords,
		Agent:      collaborationHTTPAgent{citation: citation},
		SessionTTL: time.Hour,
		DraftTTL:   time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	customer, err := app.Register(context.Background(), application.RegisterCommand{Email: "r82-customer@example.com", Password: "customer-password", DisplayName: "R8.2 Customer"})
	if err != nil {
		t.Fatal(err)
	}
	support := seedCollaborationUser(t, store, passwords, customer.ID, "r82-support@example.com", "R8.2 Support", identity.RoleSupportAgent)
	other, err := app.Register(context.Background(), application.RegisterCommand{Email: "r82-other@example.com", Password: "other-password", DisplayName: "Other Customer"})
	if err != nil {
		t.Fatal(err)
	}
	customerLogin, err := app.Login(context.Background(), application.LoginCommand{Email: customer.Email, Password: "customer-password"})
	if err != nil {
		t.Fatal(err)
	}
	otherLogin, err := app.Login(context.Background(), application.LoginCommand{Email: other.Email, Password: "other-password"})
	if err != nil {
		t.Fatal(err)
	}

	device, err := app.CreateDevice(context.Background(), application.CreateDeviceCommand{Actor: customer, Brand: "Creality", Model: "Ender-3 V2"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := app.CreateDiagnosticSession(context.Background(), application.CreateDiagnosticSessionCommand{Actor: customer, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	result, err := app.SendDiagnosticMessage(context.Background(), application.SendDiagnosticMessageCommand{Actor: customer, SessionID: session.ID, Content: "需要事件补偿", IdempotencyKey: "r82-diagnostic-event-01"})
	if err != nil || result.WorkOrderDraft == nil {
		t.Fatalf("diagnostic result = %#v, %v", result, err)
	}
	order, err := app.ConfirmWorkOrder(context.Background(), application.ConfirmWorkOrderCommand{Actor: customer, WorkOrderID: result.WorkOrderDraft.DraftID, DraftHash: result.WorkOrderDraft.DraftHash, ConfirmationToken: result.WorkOrderDraft.OneTimeConfirmationToken, IdempotencyKey: "r82-confirm-event-0001"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.TransitionWorkOrder(context.Background(), application.TransitionCommand{Actor: support, WorkOrderID: order.ID, ToStatus: workorder.StatusAssigned, IdempotencyKey: "r82-transition-event-01"}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.AddWorkOrderComment(context.Background(), application.AddWorkOrderCommentCommand{Actor: customer, WorkOrderID: order.ID, Visibility: workorder.CommentCustomer, Body: "请补偿最新事件", IdempotencyKey: "r82-comment-event-0001"}); err != nil {
		t.Fatal(err)
	}

	handler, err := NewServer(app, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client := &http.Client{Timeout: 3 * time.Second}

	first := doJSON(t, client, http.MethodGet, server.URL+"/v1/work-orders/"+order.ID.String()+"/events?limit=1", customerLogin.SessionToken, nil)
	if first.StatusCode != http.StatusOK {
		t.Fatalf("first event page status=%d body=%s", first.StatusCode, readBody(first))
	}
	var firstPage workOrderEventPageResponse
	if err := json.NewDecoder(first.Body).Decode(&firstPage); err != nil {
		t.Fatal(err)
	}
	first.Body.Close()
	if len(firstPage.Events) != 1 || !firstPage.HasMore || firstPage.NextSequence != firstPage.Events[0].Sequence {
		t.Fatalf("first event page=%#v", firstPage)
	}

	second := doJSON(t, client, http.MethodGet, server.URL+"/v1/work-orders/"+order.ID.String()+"/events?afterSequence="+itoa(firstPage.NextSequence)+"&limit=10", customerLogin.SessionToken, nil)
	if second.StatusCode != http.StatusOK {
		t.Fatalf("second event page status=%d body=%s", second.StatusCode, readBody(second))
	}
	var secondPage workOrderEventPageResponse
	if err := json.NewDecoder(second.Body).Decode(&secondPage); err != nil {
		t.Fatal(err)
	}
	second.Body.Close()
	if len(secondPage.Events) != 2 || secondPage.HasMore || secondPage.Events[0].Sequence <= firstPage.NextSequence {
		t.Fatalf("second event page=%#v", secondPage)
	}
	duplicate := doJSON(t, client, http.MethodGet, server.URL+"/v1/work-orders/"+order.ID.String()+"/events?afterSequence="+itoa(secondPage.NextSequence), customerLogin.SessionToken, nil)
	if duplicate.StatusCode != http.StatusOK {
		t.Fatalf("duplicate compensation status=%d body=%s", duplicate.StatusCode, readBody(duplicate))
	}
	var duplicatePage workOrderEventPageResponse
	if err := json.NewDecoder(duplicate.Body).Decode(&duplicatePage); err != nil {
		t.Fatal(err)
	}
	duplicate.Body.Close()
	if len(duplicatePage.Events) != 0 || duplicatePage.NextSequence != secondPage.NextSequence {
		t.Fatalf("duplicate compensation page=%#v", duplicatePage)
	}
	invalidLimit := doJSON(t, client, http.MethodGet, server.URL+"/v1/work-orders/"+order.ID.String()+"/events?limit=0", customerLogin.SessionToken, nil)
	if invalidLimit.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid event limit status=%d body=%s", invalidLimit.StatusCode, readBody(invalidLimit))
	}

	forbidden := doJSON(t, client, http.MethodGet, server.URL+"/v1/work-orders/"+order.ID.String()+"/events", otherLogin.SessionToken, nil)
	if forbidden.StatusCode != http.StatusNotFound {
		t.Fatalf("invisible event page status=%d body=%s", forbidden.StatusCode, readBody(forbidden))
	}

	request, err := http.NewRequest(http.MethodGet, server.URL+"/v1/realtime/work-orders?workOrderId="+order.ID.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+customerLogin.SessionToken)
	request.Header.Set("Last-Event-ID", itoa(firstPage.NextSequence))
	stream, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(stream.Body)
	ready := readSSEBlock(t, reader)
	if !strings.Contains(ready, "event: ready") || !strings.Contains(ready, `"afterSequence":1`) {
		stream.Body.Close()
		t.Fatalf("unexpected event stream ready block: %s", ready)
	}
	event := readSSEBlock(t, reader)
	if !strings.Contains(event, "event: work_order.event") || !strings.Contains(event, `"sequence":`) {
		stream.Body.Close()
		t.Fatalf("unexpected event stream block: %s", event)
	}
	stream.Body.Close()
}

func readSSEBlock(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	var builder strings.Builder
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read SSE block: %v", err)
		}
		builder.WriteString(line)
		if line == "\n" || line == "\r\n" {
			return builder.String()
		}
	}
}

func itoa(value int64) string {
	return strconv.FormatInt(value, 10)
}
