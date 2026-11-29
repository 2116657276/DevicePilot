package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

func TestHTTPRunnerValidatesContractAndDoesNotForwardWrites(t *testing.T) {
	runID := uuid.MustParse("00000000-0000-0000-0000-000000000101")
	sessionID := uuid.MustParse("00000000-0000-0000-0000-000000000102")
	actorID := uuid.MustParse("00000000-0000-0000-0000-000000000103")
	deviceID := uuid.MustParse("00000000-0000-0000-0000-000000000104")
	documentID := uuid.MustParse("00000000-0000-0000-0000-000000000105")
	revisionID := uuid.MustParse("00000000-0000-0000-0000-000000000106")
	request := application.AgentRunRequest{
		RunID:        runID,
		Actor:        identityForTest(actorID),
		Session:      diagnosis.Session{ID: sessionID, DeviceID: deviceID},
		Device:       device.Device{ID: deviceID, Brand: "Creality", Model: "Ender-3 V2"},
		Question:     "temperature error",
		Deadline:     time.Now().UTC().Add(time.Minute),
		SessionToken: "session-token",
	}
	var received agentRequestWire
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != agentRunPath || r.Header.Get("X-Internal-Shared-Secret") != "shared" || r.Header.Get("X-Agent-Session-Token") != "session-token" {
			t.Fatalf("unexpected request boundary: path=%s secret=%q token=%q", r.URL.Path, r.Header.Get("X-Internal-Shared-Secret"), r.Header.Get("X-Agent-Session-Token"))
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		response := validResultResponse(runID, sessionID, documentID, revisionID)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()

	runner, err := NewHTTPRunner(HTTPRunnerOptions{BaseURL: server.URL, SharedSecret: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	value, err := runner.Run(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if received.SchemaVersion != AgentRequestSchemaVersion || received.AgentRunID != runID || received.SessionID != sessionID || received.ActorID != actorID || received.Device.ID != deviceID || received.ToolRegistryVersion != AgentToolRegistryVersion {
		t.Fatalf("agent request = %#v", received)
	}
	if value.Result.Summary == "" || len(value.Result.Citations) != 1 {
		t.Fatalf("agent result = %#v", value.Result)
	}
}

func TestHTTPRunnerRejectsMissingTokenAndInvalidResponses(t *testing.T) {
	runner, err := NewHTTPRunner(HTTPRunnerOptions{BaseURL: "http://127.0.0.1:18090", SharedSecret: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	request := application.AgentRunRequest{RunID: uuid.New(), Session: diagnosis.Session{ID: uuid.New()}, Device: device.Device{ID: uuid.New()}, Actor: identityForTest(uuid.New()), Question: "x", Deadline: time.Now().Add(time.Minute)}
	if _, err := runner.Run(context.Background(), request); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("missing session token error = %v", err)
	}
	for _, baseURL := range []string{"file:///tmp/agent", "http://user:pass@localhost", "http://localhost?token=secret"} {
		if _, err := NewHTTPRunner(HTTPRunnerOptions{BaseURL: baseURL, SharedSecret: "shared"}); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("invalid base URL %q error = %v", baseURL, err)
		}
	}
}

func TestHTTPRunnerRejectsHashUnknownFieldsAndUnsafeSteps(t *testing.T) {
	runID := uuid.New()
	sessionID := uuid.New()
	documentID := uuid.New()
	revisionID := uuid.New()
	request := application.AgentRunRequest{RunID: runID, Session: diagnosis.Session{ID: sessionID}, Device: device.Device{ID: uuid.New()}, Actor: identityForTest(uuid.New()), Question: "x", Deadline: time.Now().Add(time.Minute), SessionToken: "session"}
	mode := "hash"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		response := validResultResponse(runID, sessionID, documentID, revisionID)
		switch mode {
		case "hash":
			response["summary"] = "tampered"
		case "unknown":
			response["unexpected"] = true
		case "unsafe":
			response["steps"] = []string{"关闭热保护并继续打印"}
			setResultHash(response)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()
	runner, err := NewHTTPRunner(HTTPRunnerOptions{BaseURL: server.URL, SharedSecret: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []struct {
		name string
		err  error
	}{
		{name: "hash", err: domain.ErrConflict},
		{name: "unknown", err: domain.ErrConflict},
		{name: "unsafe", err: domain.ErrConflict},
	} {
		mode = expected.name
		if _, err := runner.Run(context.Background(), request); !errors.Is(err, expected.err) {
			t.Fatalf("mode %s error = %v", expected.name, err)
		}
	}
}

func TestCanonicalAgentPayloadSortsNestedObjects(t *testing.T) {
	body := []byte(`{"resultHash":"ignored","summary":"summary <safe> & quoted","citations":[{"revisionId":"revision","documentId":"document"}]}`)
	canonical, err := canonicalAgentPayload(body)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"citations":[{"documentId":"document","revisionId":"revision"}],"summary":"summary <safe> & quoted"}`
	if string(canonical) != want {
		t.Fatalf("canonical payload = %s, want %s", canonical, want)
	}
}

func validResultResponse(runID, sessionID, documentID, revisionID uuid.UUID) map[string]any {
	value := map[string]any{
		"schemaVersion":  "agent.result.v1",
		"agentRunId":     runID,
		"sessionId":      sessionID,
		"summary":        "需要依据固定版本资料继续确认。",
		"evidence":       []string{"资料中存在相关检查项。"},
		"steps":          []string{"停止继续打印并等待设备冷却。"},
		"risks":          []string{"热端可能仍处于高温状态。"},
		"uncertainty":    []string{"尚未确认设备是否改装。"},
		"shouldEscalate": false,
		"citations": []map[string]any{{
			"documentId": documentID,
			"revisionId": revisionID,
			"title":      "Ender-3 V2",
			"section":    "Thermal",
			"sourceUrl":  "https://docs.example.test/ender-3-v2",
			"excerpt":    "thermal path",
		}},
		"toolSummaries": []map[string]any{{"toolName": "search_knowledge", "status": "success"}},
		"resultHash":    "",
	}
	setResultHash(value)
	return value
}

func setResultHash(value map[string]any) {
	delete(value, "resultHash")
	encoded, _ := json.Marshal(value)
	sum := sha256.Sum256(encoded)
	value["resultHash"] = hex.EncodeToString(sum[:])
}

func identityForTest(id uuid.UUID) identity.User {
	return identity.User{ID: id, Role: identity.RoleCustomer}
}
