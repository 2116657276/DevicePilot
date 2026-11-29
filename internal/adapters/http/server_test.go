package httpadapter

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/2116657276/DevicePilot/internal/adapters/agent"
	capabilityadapter "github.com/2116657276/DevicePilot/internal/adapters/capability"
	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/platform"
)

func TestRequiresAuthenticationDefaultsToProtectedV1Routes(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{path: "/v1/auth/login", want: false},
		{path: "/v1/auth/register", want: false},
		{path: "/v1/auth/logout", want: true},
		{path: "/v1/devices", want: true},
		{path: "/v1/future-sensitive-endpoint", want: true},
		{path: "/healthz", want: false},
		{path: "/metrics", want: false},
	}
	for _, test := range tests {
		t.Run(test.path, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, test.path, nil)
			if got := requiresAuthentication(r); got != test.want {
				t.Fatalf("requiresAuthentication(%q) = %v, want %v", test.path, got, test.want)
			}
		})
	}
}

func TestHTTPErrorMapsDiagnosticIdempotencyInProgress(t *testing.T) {
	status, code, _ := httpError(domain.ErrIdempotencyInProgress)
	if status != http.StatusConflict || code != "idempotency_in_progress" {
		t.Fatalf("idempotency in-progress error = (%d, %q), want (409, idempotency_in_progress)", status, code)
	}
}

func TestSecurityHeadersCoverPublicProtectedAndNotFoundResponses(t *testing.T) {
	store := memory.NewStore()
	app, err := application.NewService(application.ServiceOptions{Store: store, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{}, Passwords: application.BcryptPasswordHasher{Cost: 4}, Agent: agent.Unavailable{}})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewServer(app, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		path string
		want int
	}{
		{name: "public health", path: "/healthz", want: http.StatusOK},
		{name: "protected route", path: "/v1/devices", want: http.StatusUnauthorized},
		{name: "not found", path: "/does-not-exist", want: http.StatusNotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, test.path, nil))
			if recorder.Code != test.want {
				t.Fatalf("status = %d, want %d; body=%s", recorder.Code, test.want, recorder.Body.String())
			}
			assertSecurityHeaders(t, recorder.Header())
		})
	}
}

func TestOperationalEndpointsRequireLoopbackPeer(t *testing.T) {
	store := memory.NewStore()
	app, err := application.NewService(application.ServiceOptions{Store: store, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{}, Passwords: application.BcryptPasswordHasher{Cost: 4}, Agent: agent.Unavailable{}})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewServer(app, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/readyz", "/metrics"} {
		t.Run(path, func(t *testing.T) {
			remote := httptest.NewRequest(http.MethodGet, path, nil)
			remote.RemoteAddr = "203.0.113.10:9000"
			remoteRecorder := httptest.NewRecorder()
			handler.ServeHTTP(remoteRecorder, remote)
			if remoteRecorder.Code != http.StatusNotFound {
				t.Fatalf("remote %s status = %d, want 404", path, remoteRecorder.Code)
			}
			local := httptest.NewRequest(http.MethodGet, path, nil)
			local.RemoteAddr = "127.0.0.1:9000"
			localRecorder := httptest.NewRecorder()
			handler.ServeHTTP(localRecorder, local)
			if localRecorder.Code != http.StatusOK {
				t.Fatalf("loopback %s status = %d, want 200", path, localRecorder.Code)
			}
		})
	}
}

func TestListDeviceDiagnosticCapabilitiesRestrictsToOwnedExactSupportedSlices(t *testing.T) {
	manifest, err := capabilityadapter.LoadManifest(filepath.Join("..", "..", "..", "data", "capabilities", "diagnostic-capabilities.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	store := memory.NewStore()
	app, err := application.NewService(application.ServiceOptions{Store: store, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{}, Passwords: application.BcryptPasswordHasher{Cost: 4}, Agent: agent.Unavailable{}, CapabilityManifest: &manifest})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := app.Register(context.Background(), application.RegisterCommand{Email: "catalog-owner@example.com", Password: "correct horse", DisplayName: "Catalog Owner"})
	if err != nil {
		t.Fatal(err)
	}
	ownerLogin, err := app.Login(context.Background(), application.LoginCommand{Email: "catalog-owner@example.com", Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.Register(context.Background(), application.RegisterCommand{Email: "catalog-foreign@example.com", Password: "correct horse", DisplayName: "Catalog Foreign"}); err != nil {
		t.Fatal(err)
	}
	foreignLogin, err := app.Login(context.Background(), application.LoginCommand{Email: "catalog-foreign@example.com", Password: "correct horse"})
	if err != nil {
		t.Fatal(err)
	}
	device, err := app.CreateDevice(context.Background(), application.CreateDeviceCommand{Actor: owner, Brand: "Voron", Model: "V2.4"})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewServer(app, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	response := doJSON(t, server.Client(), http.MethodGet, server.URL+"/v1/devices/"+device.ID.String()+"/diagnostic-capabilities", ownerLogin.SessionToken, nil)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("catalog status = %d, body = %s", response.StatusCode, readBody(response))
	}
	var catalog deviceDiagnosticCapabilityListResponse
	if err := json.NewDecoder(response.Body).Decode(&catalog); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if len(catalog.Items) != 2 || catalog.Items[0].CapabilityID != "voron-v24-klipper-configuration-organization" || catalog.Items[1].CapabilityID != "voron-v24-motion-calibration" {
		t.Fatalf("catalog items = %#v", catalog.Items)
	}
	if catalog.Items[0].IntentLabel != "配置组织" || catalog.Items[0].FirmwareFamily != "klipper" || catalog.Items[0].KnowledgeLayer != "exact_model" || catalog.Items[0].RiskLevel != "low" {
		t.Fatalf("catalog item unexpectedly omitted scope summary: %#v", catalog.Items[0])
	}

	foreignResponse := doJSON(t, server.Client(), http.MethodGet, server.URL+"/v1/devices/"+device.ID.String()+"/diagnostic-capabilities", foreignLogin.SessionToken, nil)
	if foreignResponse.StatusCode != http.StatusNotFound {
		t.Fatalf("foreign catalog status = %d, body = %s", foreignResponse.StatusCode, readBody(foreignResponse))
	}
	foreignResponse.Body.Close()
}

func assertSecurityHeaders(t *testing.T, headers http.Header) {
	t.Helper()
	want := map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
		"Referrer-Policy":         "strict-origin-when-cross-origin",
		"Permissions-Policy":      "camera=(), microphone=(), geolocation=()",
		"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'",
	}
	for name, expected := range want {
		if got := headers.Get(name); got != expected {
			t.Errorf("%s = %q, want %q", name, got, expected)
		}
	}
}

func TestHTTPVerticalSlice(t *testing.T) {
	store := memory.NewStore()
	app, err := application.NewService(application.ServiceOptions{Store: store, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{}, Passwords: application.BcryptPasswordHasher{Cost: 4}, Agent: agent.Unavailable{}})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewServer(app, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	register := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/auth/register", "", map[string]any{"email": "customer@example.com", "password": "correct horse", "displayName": "Customer"})
	if register.StatusCode != http.StatusCreated {
		t.Fatalf("register status = %d, body = %s", register.StatusCode, readBody(register))
	}
	login := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/auth/login", "", map[string]any{"email": "customer@example.com", "password": "correct horse"})
	if login.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", login.StatusCode, readBody(login))
	}
	var loginBody loginResponse
	if err := json.NewDecoder(login.Body).Decode(&loginBody); err != nil {
		t.Fatal(err)
	}
	login.Body.Close()
	if loginBody.SessionToken == "" {
		t.Fatal("login did not return session token")
	}

	deviceHTTPResponse := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/devices", loginBody.SessionToken, map[string]any{"brand": "Marlin", "model": "Reference"})
	if deviceHTTPResponse.StatusCode != http.StatusCreated {
		t.Fatalf("create device status = %d, body = %s", deviceHTTPResponse.StatusCode, readBody(deviceHTTPResponse))
	}
	var created deviceResponse
	if err := json.NewDecoder(deviceHTTPResponse.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	deviceHTTPResponse.Body.Close()
	secondDeviceHTTPResponse := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/devices", loginBody.SessionToken, map[string]any{"brand": "Marlin", "model": "Reference-2"})
	if secondDeviceHTTPResponse.StatusCode != http.StatusCreated {
		t.Fatalf("create second device status = %d, body = %s", secondDeviceHTTPResponse.StatusCode, readBody(secondDeviceHTTPResponse))
	}
	secondDeviceHTTPResponse.Body.Close()
	list := doJSON(t, server.Client(), http.MethodGet, server.URL+"/v1/devices", loginBody.SessionToken, nil)
	if list.StatusCode != http.StatusOK {
		t.Fatalf("list devices status = %d, body = %s", list.StatusCode, readBody(list))
	}
	var devicePage deviceListResponse
	if err := json.NewDecoder(list.Body).Decode(&devicePage); err != nil {
		t.Fatal(err)
	}
	list.Body.Close()
	if len(devicePage.Items) != 2 || devicePage.NextCursor != "" {
		t.Fatalf("unexpected default device page = %#v", devicePage)
	}
	firstPage := doJSON(t, server.Client(), http.MethodGet, server.URL+"/v1/devices?pageSize=1", loginBody.SessionToken, nil)
	if firstPage.StatusCode != http.StatusOK {
		t.Fatalf("first device page status = %d, body = %s", firstPage.StatusCode, readBody(firstPage))
	}
	var firstDevicePage deviceListResponse
	if err := json.NewDecoder(firstPage.Body).Decode(&firstDevicePage); err != nil {
		t.Fatal(err)
	}
	firstPage.Body.Close()
	if len(firstDevicePage.Items) != 1 || firstDevicePage.NextCursor == "" {
		t.Fatalf("unexpected first device page = %#v", firstDevicePage)
	}
	secondPage := doJSON(t, server.Client(), http.MethodGet, server.URL+"/v1/devices?pageSize=1&cursor="+firstDevicePage.NextCursor, loginBody.SessionToken, nil)
	if secondPage.StatusCode != http.StatusOK {
		t.Fatalf("second device page status = %d, body = %s", secondPage.StatusCode, readBody(secondPage))
	}
	var secondDevicePage deviceListResponse
	if err := json.NewDecoder(secondPage.Body).Decode(&secondDevicePage); err != nil {
		t.Fatal(err)
	}
	secondPage.Body.Close()
	if len(secondDevicePage.Items) != 1 || secondDevicePage.NextCursor != "" || secondDevicePage.Items[0].ID == firstDevicePage.Items[0].ID {
		t.Fatalf("unexpected second device page = %#v", secondDevicePage)
	}
	workOrders := doJSON(t, server.Client(), http.MethodGet, server.URL+"/v1/work-orders", loginBody.SessionToken, nil)
	if workOrders.StatusCode != http.StatusOK {
		t.Fatalf("list work orders status = %d, body = %s", workOrders.StatusCode, readBody(workOrders))
	}
	var workOrderPage workOrderListResponse
	if err := json.NewDecoder(workOrders.Body).Decode(&workOrderPage); err != nil {
		t.Fatal(err)
	}
	workOrders.Body.Close()
	if len(workOrderPage.Items) != 0 || workOrderPage.NextCursor != "" || workOrderPage.Summary.Total != 0 || workOrderPage.Summary.Active != 0 || workOrderPage.Summary.Urgent != 0 || workOrderPage.Summary.Unassigned != 0 {
		t.Fatalf("unexpected empty work order page = %#v", workOrderPage)
	}
	invalidQuery := doJSON(t, server.Client(), http.MethodGet, server.URL+"/v1/devices?pageSize=not-a-number", loginBody.SessionToken, nil)
	if invalidQuery.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid query status = %d, body = %s", invalidQuery.StatusCode, readBody(invalidQuery))
	}
	var invalidProblem Problem
	if err := json.NewDecoder(invalidQuery.Body).Decode(&invalidProblem); err != nil {
		t.Fatal(err)
	}
	invalidQuery.Body.Close()
	if invalidProblem.Code != "validation_error" || invalidProblem.TraceId == "" {
		t.Fatalf("invalid query problem = %#v", invalidProblem)
	}

	session := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/diagnostic-sessions", loginBody.SessionToken, map[string]any{"deviceId": created.ID.String()})
	if session.StatusCode != http.StatusCreated {
		t.Fatalf("create session status = %d, body = %s", session.StatusCode, readBody(session))
	}
	var createdSession diagnosticSessionResponse
	if err := json.NewDecoder(session.Body).Decode(&createdSession); err != nil {
		t.Fatal(err)
	}
	session.Body.Close()

	message := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/diagnostic-sessions/"+createdSession.ID.String()+"/messages", loginBody.SessionToken, map[string]any{"content": "无法确认的故障"})
	if message.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("missing idempotency status = %d, body = %s", message.StatusCode, readBody(message))
	}

	request := bytes.NewBufferString(`{"content":"无法确认的故障"}`)
	httpRequest, err := http.NewRequest(http.MethodPost, server.URL+"/v1/diagnostic-sessions/"+createdSession.ID.String()+"/messages", request)
	if err != nil {
		t.Fatal(err)
	}
	httpRequest.Header.Set("Authorization", "Bearer "+loginBody.SessionToken)
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Idempotency-Key", "diagnostic-http-0001")
	response, err := server.Client().Do(httpRequest)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("diagnostic status = %d, body = %s", response.StatusCode, readBody(response))
	}
	var result diagnosticResultResponse
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if !result.ShouldEscalate || len(result.Citations) != 0 {
		t.Fatalf("unexpected diagnostic result = %#v", result)
	}
	historyResponse, err := http.NewRequest(http.MethodGet, server.URL+"/v1/diagnostic-sessions/"+createdSession.ID.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	historyResponse.Header.Set("Authorization", "Bearer "+loginBody.SessionToken)
	history, err := server.Client().Do(historyResponse)
	if err != nil {
		t.Fatal(err)
	}
	if history.StatusCode != http.StatusOK {
		t.Fatalf("history status = %d, body = %s", history.StatusCode, readBody(history))
	}
	var historyBody diagnosticSessionHistoryResponse
	if err := json.NewDecoder(history.Body).Decode(&historyBody); err != nil {
		t.Fatal(err)
	}
	history.Body.Close()
	if len(historyBody.Messages) != 1 || historyBody.Messages[0].Sequence < 1 || historyBody.Messages[0].Result == nil {
		t.Fatalf("unexpected history = %#v", historyBody)
	}
	if historyBody.Messages[0].Result.WorkOrderDraft != nil && historyBody.Messages[0].Result.WorkOrderDraft.OneTimeConfirmationToken != "" {
		t.Fatal("history exposed one-time confirmation token")
	}
	lastSequence := historyBody.Messages[0].Sequence
	replayRequest, err := http.NewRequest(http.MethodGet, server.URL+"/v1/diagnostic-sessions/"+createdSession.ID.String()+"?afterSequence="+strconv.FormatInt(lastSequence, 10), nil)
	if err != nil {
		t.Fatal(err)
	}
	replayRequest.Header.Set("Authorization", "Bearer "+loginBody.SessionToken)
	replay, err := server.Client().Do(replayRequest)
	if err != nil {
		t.Fatal(err)
	}
	if replay.StatusCode != http.StatusOK {
		t.Fatalf("history replay status = %d, body = %s", replay.StatusCode, readBody(replay))
	}
	var replayBody diagnosticSessionHistoryResponse
	if err := json.NewDecoder(replay.Body).Decode(&replayBody); err != nil {
		t.Fatal(err)
	}
	replay.Body.Close()
	if len(replayBody.Messages) != 0 || replayBody.NextCursor != lastSequence {
		t.Fatalf("unexpected replay = %#v", replayBody)
	}
	sseRequest, err := http.NewRequest(http.MethodGet, server.URL+"/v1/realtime/diagnosis?sessionId="+createdSession.ID.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	sseRequest.Header.Set("Authorization", "Bearer "+loginBody.SessionToken)
	sse, err := server.Client().Do(sseRequest)
	if err != nil {
		t.Fatal(err)
	}
	sseBody, err := io.ReadAll(sse.Body)
	sse.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if sse.StatusCode != http.StatusOK || !bytes.Contains(sseBody, []byte("event: diagnosis.message")) || !bytes.Contains(sseBody, []byte("id: "+strconv.FormatInt(lastSequence, 10))) {
		t.Fatalf("unexpected SSE response: status=%d body=%s", sse.StatusCode, sseBody)
	}
	reconnectRequest, err := http.NewRequest(http.MethodGet, server.URL+"/v1/realtime/diagnosis?sessionId="+createdSession.ID.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	reconnectRequest.Header.Set("Authorization", "Bearer "+loginBody.SessionToken)
	reconnectRequest.Header.Set("Last-Event-ID", strconv.FormatInt(lastSequence, 10))
	reconnect, err := server.Client().Do(reconnectRequest)
	if err != nil {
		t.Fatal(err)
	}
	reconnectBody, err := io.ReadAll(reconnect.Body)
	reconnect.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if reconnect.StatusCode != http.StatusOK || bytes.Contains(reconnectBody, []byte("event: diagnosis.message")) {
		t.Fatalf("SSE replayed an acknowledged message: status=%d body=%s", reconnect.StatusCode, reconnectBody)
	}
	logout := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/auth/logout", loginBody.SessionToken, nil)
	if logout.StatusCode != http.StatusNoContent {
		t.Fatalf("logout status = %d, body = %s", logout.StatusCode, readBody(logout))
	}
	unauthorized := doJSON(t, server.Client(), http.MethodGet, server.URL+"/v1/devices", loginBody.SessionToken, nil)
	if unauthorized.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked session status = %d, body = %s", unauthorized.StatusCode, readBody(unauthorized))
	}
	metrics := doJSON(t, server.Client(), http.MethodGet, server.URL+"/metrics", "", nil)
	if metrics.StatusCode != http.StatusOK {
		t.Fatalf("metrics status = %d, body = %s", metrics.StatusCode, readBody(metrics))
	}
	metricsBody, err := io.ReadAll(metrics.Body)
	metrics.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(metricsBody, []byte("http_requests_total")) || !bytes.Contains(metricsBody, []byte("login_attempts_total")) || !bytes.Contains(metricsBody, []byte("diagnostic_outcomes_total")) || !bytes.Contains(metricsBody, []byte("agent_runs_total")) || !bytes.Contains(metricsBody, []byte(`capability_status="unscoped"`)) || bytes.Contains(metricsBody, []byte("customer@example.com")) || bytes.Contains(metricsBody, []byte("无法确认的故障")) {
		t.Fatalf("unexpected metrics body = %s", metricsBody)
	}
}

func TestHTTPWorkOrderQueueFiltersRespectRoleAndValidation(t *testing.T) {
	store := memory.NewStore()
	app, err := application.NewService(application.ServiceOptions{Store: store, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{}, Passwords: application.BcryptPasswordHasher{Cost: 4}, Agent: agent.Unavailable{}})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewServer(app, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()

	register := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/auth/register", "", map[string]any{"email": "queue-customer@example.com", "password": "correct horse", "displayName": "Queue Customer"})
	if register.StatusCode != http.StatusCreated {
		t.Fatalf("register status = %d, body = %s", register.StatusCode, readBody(register))
	}
	register.Body.Close()
	login := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/auth/login", "", map[string]any{"email": "queue-customer@example.com", "password": "correct horse"})
	if login.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", login.StatusCode, readBody(login))
	}
	var loginBody loginResponse
	if err := json.NewDecoder(login.Body).Decode(&loginBody); err != nil {
		t.Fatal(err)
	}
	login.Body.Close()

	valid := doJSON(t, server.Client(), http.MethodGet, server.URL+"/v1/work-orders?queue=all&status=submitted&priority=urgent", loginBody.SessionToken, nil)
	if valid.StatusCode != http.StatusOK {
		t.Fatalf("valid queue status = %d, body = %s", valid.StatusCode, readBody(valid))
	}
	var page workOrderListResponse
	if err := json.NewDecoder(valid.Body).Decode(&page); err != nil {
		t.Fatal(err)
	}
	valid.Body.Close()
	if page.Summary.Total != 0 || page.Summary.Active != 0 || page.Summary.Urgent != 0 || page.Summary.Unassigned != 0 {
		t.Fatalf("unexpected queue summary = %#v", page.Summary)
	}

	forbidden := doJSON(t, server.Client(), http.MethodGet, server.URL+"/v1/work-orders?queue=mine", loginBody.SessionToken, nil)
	if forbidden.StatusCode != http.StatusForbidden {
		t.Fatalf("customer mine status = %d, body = %s", forbidden.StatusCode, readBody(forbidden))
	}
	var forbiddenProblem Problem
	if err := json.NewDecoder(forbidden.Body).Decode(&forbiddenProblem); err != nil {
		t.Fatal(err)
	}
	forbidden.Body.Close()
	if forbiddenProblem.Code != "forbidden" {
		t.Fatalf("customer mine problem = %#v", forbiddenProblem)
	}
	assigneeForbidden := doJSON(t, server.Client(), http.MethodGet, server.URL+"/v1/work-orders?assigneeId=00000000-0000-0000-0000-000000000012", loginBody.SessionToken, nil)
	if assigneeForbidden.StatusCode != http.StatusForbidden {
		t.Fatalf("customer assignee filter status = %d, body = %s", assigneeForbidden.StatusCode, readBody(assigneeForbidden))
	}
	assigneeForbidden.Body.Close()

	invalid := doJSON(t, server.Client(), http.MethodGet, server.URL+"/v1/work-orders?status=not-a-status", loginBody.SessionToken, nil)
	if invalid.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid status = %d, body = %s", invalid.StatusCode, readBody(invalid))
	}
	var invalidProblem Problem
	if err := json.NewDecoder(invalid.Body).Decode(&invalidProblem); err != nil {
		t.Fatal(err)
	}
	invalid.Body.Close()
	if invalidProblem.Code != "validation_error" {
		t.Fatalf("invalid status problem = %#v", invalidProblem)
	}
}

func TestHTTPLoginRateLimit(t *testing.T) {
	store := memory.NewStore()
	app, err := application.NewService(application.ServiceOptions{Store: store, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{}, Passwords: application.BcryptPasswordHasher{Cost: 4}, Agent: agent.Unavailable{}})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewServerWithOptions(app, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), ServerOptions{LoginRateLimitPerMinute: 1})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	register := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/auth/register", "", map[string]any{"email": "rate@example.com", "password": "correct horse", "displayName": "Rate Test"})
	if register.StatusCode != http.StatusCreated {
		t.Fatalf("register status = %d, body = %s", register.StatusCode, readBody(register))
	}
	register.Body.Close()
	first := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/auth/login", "", map[string]any{"email": "rate@example.com", "password": "correct horse"})
	if first.StatusCode != http.StatusOK {
		t.Fatalf("first login status = %d, body = %s", first.StatusCode, readBody(first))
	}
	first.Body.Close()
	second := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/auth/login", "", map[string]any{"email": "rate@example.com", "password": "correct horse"})
	if second.StatusCode != http.StatusTooManyRequests || second.Header.Get("Retry-After") == "" {
		t.Fatalf("rate limited login status = %d, retry-after=%q body=%s", second.StatusCode, second.Header.Get("Retry-After"), readBody(second))
	}
	var problem Problem
	if err := json.NewDecoder(second.Body).Decode(&problem); err != nil {
		t.Fatal(err)
	}
	second.Body.Close()
	if problem.Code != "rate_limited" || problem.TraceId == "" {
		t.Fatalf("rate limit problem = %#v", problem)
	}
}

func TestHTTPRegistrationRateLimit(t *testing.T) {
	store := memory.NewStore()
	app, err := application.NewService(application.ServiceOptions{Store: store, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, Tokens: application.RandomTokenIssuer{}, Passwords: application.BcryptPasswordHasher{Cost: 4}, Agent: agent.Unavailable{}})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := NewServerWithOptions(app, nil, slog.New(slog.NewTextHandler(io.Discard, nil)), ServerOptions{RegistrationRateLimitPerMinute: 1})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	defer server.Close()
	first := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/auth/register", "", map[string]any{"email": "first-registration@example.com", "password": "correct horse", "displayName": "First"})
	if first.StatusCode != http.StatusCreated {
		t.Fatalf("first registration status = %d, body = %s", first.StatusCode, readBody(first))
	}
	first.Body.Close()
	second := doJSON(t, server.Client(), http.MethodPost, server.URL+"/v1/auth/register", "", map[string]any{"email": "second-registration@example.com", "password": "correct horse", "displayName": "Second"})
	if second.StatusCode != http.StatusTooManyRequests || second.Header.Get("Retry-After") == "" {
		t.Fatalf("rate limited registration status = %d, retry-after=%q body=%s", second.StatusCode, second.Header.Get("Retry-After"), readBody(second))
	}
	var problem Problem
	if err := json.NewDecoder(second.Body).Decode(&problem); err != nil {
		t.Fatal(err)
	}
	second.Body.Close()
	if problem.Code != "rate_limited" {
		t.Fatalf("registration rate limit problem = %#v", problem)
	}
}

func doJSON(t *testing.T, client *http.Client, method, url, token string, value any) *http.Response {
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
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func readBody(response *http.Response) string {
	value, _ := io.ReadAll(response.Body)
	response.Body.Close()
	return string(value)
}
