package httpadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/workorder"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
)

type collaborationHTTPAgent struct {
	citation diagnosis.Citation
}

func (a collaborationHTTPAgent) Run(context.Context, application.AgentRunRequest) (application.AgentResult, error) {
	return application.AgentResult{
		Provider: "fixture",
		Model:    "r8.1-http-fixture",
		Result: diagnosis.Result{
			Summary:        "固定资料支持进入人工协作流程。",
			Evidence:       []string{"固定版本资料包含温度路径检查项。"},
			Steps:          []string{"停止继续打印并等待设备冷却。"},
			Risks:          []string{"热端可能仍处于高温状态。"},
			Uncertainty:    []string{"尚未确认设备是否存在改装。"},
			ShouldEscalate: false,
			Citations:      []diagnosis.Citation{a.citation},
		},
		Draft: &application.DraftCandidate{
			Description:       "请工程师复核温度路径和线束连接。",
			SuggestedPriority: workorder.PriorityHigh,
		},
	}, nil
}

func TestHTTPWorkOrderCollaborationRBACIdempotencyAndRepair(t *testing.T) {
	store := memory.NewStore()
	documentID := uuid.MustParse("00000000-0000-0000-0000-000000000201")
	revisionID := uuid.MustParse("00000000-0000-0000-0000-000000000202")
	citation := diagnosis.Citation{
		DocumentID:     documentID,
		RevisionID:     revisionID,
		Title:          "Ender-3 V2 固定资料",
		Section:        "Thermal",
		SourceURL:      "https://docs.example.test/ender-3-v2",
		Excerpt:        "Check the thermal path.",
		KnowledgeLayer: "exact_model",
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
	customer, err := app.Register(context.Background(), application.RegisterCommand{Email: "r81-customer@example.com", Password: "customer-password", DisplayName: "Customer"})
	if err != nil {
		t.Fatal(err)
	}
	support := seedCollaborationUser(t, store, passwords, customer.ID, "r81-support@example.com", "Support", identity.RoleSupportAgent)
	technician := seedCollaborationUser(t, store, passwords, customer.ID, "r81-technician@example.com", "Technician", identity.RoleTechnician)
	customerLogin, err := app.Login(context.Background(), application.LoginCommand{Email: customer.Email, Password: "customer-password"})
	if err != nil {
		t.Fatal(err)
	}
	supportLogin, err := app.Login(context.Background(), application.LoginCommand{Email: support.Email, Password: "staff-password"})
	if err != nil {
		t.Fatal(err)
	}
	technicianLogin, err := app.Login(context.Background(), application.LoginCommand{Email: technician.Email, Password: "staff-password"})
	if err != nil {
		t.Fatal(err)
	}

	handler, err := NewServer(app, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	createdDeviceHTTP := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/devices", customerLogin.SessionToken, map[string]any{
		"brand": "Creality",
		"model": "Ender-3 V2",
	})
	if createdDeviceHTTP.StatusCode != http.StatusCreated {
		t.Fatalf("create device status=%d body=%s", createdDeviceHTTP.StatusCode, readBody(createdDeviceHTTP))
	}
	var device deviceResponse
	if err := json.NewDecoder(createdDeviceHTTP.Body).Decode(&device); err != nil {
		t.Fatal(err)
	}
	createdDeviceHTTP.Body.Close()

	sessionResponse := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/diagnostic-sessions", customerLogin.SessionToken, map[string]any{"deviceId": device.ID.String()})
	if sessionResponse.StatusCode != http.StatusCreated {
		t.Fatalf("create session status=%d body=%s", sessionResponse.StatusCode, readBody(sessionResponse))
	}
	var session diagnosticSessionResponse
	if err := json.NewDecoder(sessionResponse.Body).Decode(&session); err != nil {
		t.Fatal(err)
	}
	sessionResponse.Body.Close()

	diagnosticResponse := doJSONWithHeaders(t, server.Client(), http.MethodPost, server.URL+"/v1/diagnostic-sessions/"+session.ID.String()+"/messages", customerLogin.SessionToken, map[string]any{"content": "温度异常，请协作处理"}, map[string]string{"Idempotency-Key": "r81-diagnostic-0001"})
	if diagnosticResponse.StatusCode != http.StatusOK {
		t.Fatalf("diagnostic status=%d body=%s", diagnosticResponse.StatusCode, readBody(diagnosticResponse))
	}
	var diagnostic diagnosticResultResponse
	if err := json.NewDecoder(diagnosticResponse.Body).Decode(&diagnostic); err != nil {
		t.Fatal(err)
	}
	diagnosticResponse.Body.Close()
	if diagnostic.WorkOrderDraft == nil || diagnostic.WorkOrderDraft.OneTimeConfirmationToken == "" {
		t.Fatalf("expected work-order draft with one-time token: %#v", diagnostic.WorkOrderDraft)
	}

	draft := diagnostic.WorkOrderDraft
	confirmResponse := doJSONWithHeaders(t, server.Client(), http.MethodPost, server.URL+"/v1/work-orders/"+draft.DraftID.String()+"/confirm", customerLogin.SessionToken, map[string]any{
		"draftHash":         draft.DraftHash,
		"confirmationToken": draft.OneTimeConfirmationToken,
	}, map[string]string{"Idempotency-Key": "r81-confirm-0001"})
	if confirmResponse.StatusCode != http.StatusCreated {
		t.Fatalf("confirm status=%d body=%s", confirmResponse.StatusCode, readBody(confirmResponse))
	}
	var order workOrderResponse
	if err := json.NewDecoder(confirmResponse.Body).Decode(&order); err != nil {
		t.Fatal(err)
	}
	confirmResponse.Body.Close()
	if order.Status != string(workorder.StatusSubmitted) {
		t.Fatalf("confirmed order=%#v", order)
	}

	collaborators := doJSON(t, server.Client(), http.MethodGet, server.URL+"/v1/work-order-collaborators", supportLogin.SessionToken, nil)
	if collaborators.StatusCode != http.StatusOK {
		t.Fatalf("collaborators status=%d body=%s", collaborators.StatusCode, readBody(collaborators))
	}
	var collaboratorPage workOrderCollaboratorListResponse
	if err := json.NewDecoder(collaborators.Body).Decode(&collaboratorPage); err != nil {
		t.Fatal(err)
	}
	collaborators.Body.Close()
	if !containsCollaborator(collaboratorPage.Items, technician.ID) {
		t.Fatalf("technician missing from collaborators: %#v", collaboratorPage.Items)
	}

	assignment := doJSONWithHeaders(t, server.Client(), http.MethodPut, server.URL+"/v1/work-orders/"+order.ID.String()+"/assignment", supportLogin.SessionToken, map[string]any{"technicianId": technician.ID.String()}, map[string]string{"Idempotency-Key": "r81-assignment-0001"})
	if assignment.StatusCode != http.StatusOK {
		t.Fatalf("assignment status=%d body=%s", assignment.StatusCode, readBody(assignment))
	}
	assignmentBody, err := io.ReadAll(assignment.Body)
	assignment.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	var assigned workOrderResponse
	if err := json.Unmarshal(assignmentBody, &assigned); err != nil {
		t.Fatal(err)
	}
	if assigned.AssignedTechnicianID == nil || *assigned.AssignedTechnicianID != technician.ID || assigned.Status != string(workorder.StatusAssigned) {
		t.Fatalf("assigned order=%#v", assigned)
	}
	replayedAssignment := doJSONWithHeaders(t, server.Client(), http.MethodPut, server.URL+"/v1/work-orders/"+order.ID.String()+"/assignment", supportLogin.SessionToken, map[string]any{"technicianId": technician.ID.String()}, map[string]string{"Idempotency-Key": "r81-assignment-0001"})
	if replayedAssignment.StatusCode != http.StatusOK {
		t.Fatalf("assignment replay status=%d body=%s", replayedAssignment.StatusCode, readBody(replayedAssignment))
	}
	replayedAssignment.Body.Close()

	customerComment := doJSONWithHeaders(t, server.Client(), http.MethodPost, server.URL+"/v1/work-orders/"+order.ID.String()+"/comments", customerLogin.SessionToken, map[string]any{"visibility": "customer", "body": "设备仍然无法运行"}, map[string]string{"Idempotency-Key": "r81-customer-comment-0001"})
	if customerComment.StatusCode != http.StatusCreated {
		t.Fatalf("customer comment status=%d body=%s", customerComment.StatusCode, readBody(customerComment))
	}
	customerComment.Body.Close()
	internalComment := doJSONWithHeaders(t, server.Client(), http.MethodPost, server.URL+"/v1/work-orders/"+order.ID.String()+"/comments", supportLogin.SessionToken, map[string]any{"visibility": "internal", "body": "已分派给工程师"}, map[string]string{"Idempotency-Key": "r81-internal-comment-0001"})
	if internalComment.StatusCode != http.StatusCreated {
		t.Fatalf("internal comment status=%d body=%s", internalComment.StatusCode, readBody(internalComment))
	}
	internalComment.Body.Close()

	customerComments := doJSON(t, server.Client(), http.MethodGet, server.URL+"/v1/work-orders/"+order.ID.String()+"/comments", customerLogin.SessionToken, nil)
	if customerComments.StatusCode != http.StatusOK {
		t.Fatalf("customer comments status=%d body=%s", customerComments.StatusCode, readBody(customerComments))
	}
	var customerCommentList []workOrderCommentResponse
	if err := json.NewDecoder(customerComments.Body).Decode(&customerCommentList); err != nil {
		t.Fatal(err)
	}
	customerComments.Body.Close()
	if len(customerCommentList) != 1 || customerCommentList[0].Visibility != string(workorder.CommentCustomer) {
		t.Fatalf("customer comments leaked internal note: %#v", customerCommentList)
	}

	forbiddenInternal := doJSONWithHeaders(t, server.Client(), http.MethodPost, server.URL+"/v1/work-orders/"+order.ID.String()+"/comments", customerLogin.SessionToken, map[string]any{"visibility": "internal", "body": "不应写入"}, map[string]string{"Idempotency-Key": "r81-customer-internal-01"})
	if forbiddenInternal.StatusCode != http.StatusForbidden {
		t.Fatalf("customer internal comment status=%d body=%s", forbiddenInternal.StatusCode, readBody(forbiddenInternal))
	}

	transition := doJSONWithHeaders(t, server.Client(), http.MethodPost, server.URL+"/v1/work-orders/"+order.ID.String()+"/transition", technicianLogin.SessionToken, map[string]any{"toStatus": string(workorder.StatusProcessing), "note": "开始安全检查"}, map[string]string{"Idempotency-Key": "r81-processing-0001"})
	if transition.StatusCode != http.StatusOK {
		t.Fatalf("technician transition status=%d body=%s", transition.StatusCode, readBody(transition))
	}
	transition.Body.Close()

	repairPayload := map[string]any{"actualFault": "热敏电阻接触不良", "resolution": "重新固定连接线", "verification": "连续打印 20 分钟温度稳定", "partsUsed": "连接线"}
	repair := doJSONWithHeaders(t, server.Client(), http.MethodPut, server.URL+"/v1/work-orders/"+order.ID.String()+"/repair-result", technicianLogin.SessionToken, repairPayload, map[string]string{"Idempotency-Key": "r81-repair-result-0001"})
	if repair.StatusCode != http.StatusOK {
		t.Fatalf("repair result status=%d body=%s", repair.StatusCode, readBody(repair))
	}
	var savedRepair workOrderRepairResultResponse
	if err := json.NewDecoder(repair.Body).Decode(&savedRepair); err != nil {
		t.Fatal(err)
	}
	repair.Body.Close()
	if savedRepair.WorkOrderID != order.ID || savedRepair.RecordedBy != technician.ID {
		t.Fatalf("repair result=%#v", savedRepair)
	}
	repairReplay := doJSONWithHeaders(t, server.Client(), http.MethodPut, server.URL+"/v1/work-orders/"+order.ID.String()+"/repair-result", technicianLogin.SessionToken, repairPayload, map[string]string{"Idempotency-Key": "r81-repair-result-0001"})
	if repairReplay.StatusCode != http.StatusOK {
		t.Fatalf("repair replay status=%d body=%s", repairReplay.StatusCode, readBody(repairReplay))
	}
	repairReplay.Body.Close()
}

func seedCollaborationUser(t *testing.T, store *memory.Store, passwords application.BcryptPasswordHasher, actorID uuid.UUID, email, displayName string, role identity.Role) identity.User {
	t.Helper()
	user, err := identity.NewUser(uuid.New(), email, displayName, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	user.Role = role
	passwordHash, err := passwords.Hash("staff-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateUser(context.Background(), user, passwordHash, audit.Entry{ID: uuid.New(), ActorID: actorID, ActorRole: identity.RoleCustomer, ObjectType: "user", ObjectID: user.ID, Action: "test_seed", DataVersion: "r8.1-test", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	return user
}

func containsCollaborator(values []workOrderCollaboratorResponse, id uuid.UUID) bool {
	for _, value := range values {
		if value.ID == id {
			return true
		}
	}
	return false
}

func doJSONWithHeaders(t *testing.T, client *http.Client, method, url, token string, value any, headers map[string]string) *http.Response {
	t.Helper()
	var body io.Reader
	if value != nil {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	if value != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	for key, headerValue := range headers {
		request.Header.Set(key, headerValue)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	return response
}
