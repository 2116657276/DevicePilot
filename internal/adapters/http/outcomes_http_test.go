package httpadapter

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
)

func TestDiagnosticOutcomeHTTPEnforcesOwnershipAndAdminAggregation(t *testing.T) {
	store := memory.NewStore()
	now := time.Now().UTC()
	passwords := application.BcryptPasswordHasher{Cost: 4}
	admin := addQualityUser(t, store, passwords, identity.RoleAdmin, "outcome-admin@example.test", now)
	customer := addQualityUser(t, store, passwords, identity.RoleCustomer, "outcome-customer@example.test", now)
	other := addQualityUser(t, store, passwords, identity.RoleCustomer, "outcome-other@example.test", now)
	app, err := application.NewService(application.ServiceOptions{Store: store, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{}, Passwords: passwords, Agent: application.AgentRunner(agentUnavailableForKnowledgeTest{})})
	if err != nil {
		t.Fatal(err)
	}
	device, err := app.CreateDevice(context.Background(), application.CreateDeviceCommand{Actor: customer, Brand: "Voron", Model: "V2.4"})
	if err != nil {
		t.Fatal(err)
	}
	session, err := app.CreateDiagnosticSession(context.Background(), application.CreateDiagnosticSessionCommand{Actor: customer, DeviceID: device.ID})
	if err != nil {
		t.Fatal(err)
	}
	result, err := app.SendDiagnosticMessage(context.Background(), application.SendDiagnosticMessageCommand{Actor: customer, SessionID: session.ID, Content: "需要人工确认", IdempotencyKey: "outcome-http-message"})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewServerWithOptions(app, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), ServerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	login := func(user identity.User) string {
		value, loginErr := app.Login(context.Background(), application.LoginCommand{Email: user.Email, Password: "correct horse"})
		if loginErr != nil {
			t.Fatal(loginErr)
		}
		return value.SessionToken
	}
	requestBody := `{"outcome":"needs_handoff"}`
	request, err := http.NewRequest(http.MethodPut, server.URL+"/v1/diagnostic-messages/"+result.MessageID.String()+"/outcome", strings.NewReader(requestBody))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+login(other))
	request.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusForbidden {
		response.Body.Close()
		t.Fatalf("foreign feedback status = %d", response.StatusCode)
	}
	response.Body.Close()
	request, _ = http.NewRequest(http.MethodPut, server.URL+"/v1/diagnostic-messages/"+result.MessageID.String()+"/outcome", strings.NewReader(requestBody))
	request.Header.Set("Authorization", "Bearer "+login(customer))
	request.Header.Set("Content-Type", "application/json")
	response, err = server.Client().Do(request)
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("owner feedback status = %d, %v", response.StatusCode, err)
	}
	response.Body.Close()
	adminRequest, _ := http.NewRequest(http.MethodGet, server.URL+"/v1/quality/diagnostic-outcomes", nil)
	adminRequest.Header.Set("Authorization", "Bearer "+login(admin))
	adminResponse, err := server.Client().Do(adminRequest)
	if err != nil || adminResponse.StatusCode != http.StatusOK {
		t.Fatalf("admin summary status = %d, %v", adminResponse.StatusCode, err)
	}
	defer adminResponse.Body.Close()
	var summary struct {
		TotalCount        int  `json:"totalCount"`
		NeedsHandoffCount int  `json:"needsHandoffCount"`
		Observational     bool `json:"observational"`
		Buckets           []struct {
			Outcome string `json:"outcome"`
			Count   int    `json:"count"`
		} `json:"buckets"`
	}
	if err := json.NewDecoder(adminResponse.Body).Decode(&summary); err != nil {
		t.Fatal(err)
	}
	if summary.TotalCount != 1 || summary.NeedsHandoffCount != 1 || !summary.Observational || len(summary.Buckets) != 1 || summary.Buckets[0].Outcome != "needs_handoff" || summary.Buckets[0].Count != 1 {
		t.Fatalf("summary = %#v", summary)
	}
}
