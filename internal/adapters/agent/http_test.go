package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/device"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
)

func TestPiHTTPRunnerValidatesContractAndDoesNotForwardWrites(t *testing.T) {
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
		Context:      application.ConversationContext{Turn: 2, ConfirmedFacts: []string{"已确认设备处于断电状态"}, ConfirmedIntent: "thermal_scope", ConfirmedFirmwareFamily: "klipper", CapabilityID: "thermal-capability", CapabilityStatus: "supported", OutstandingQuestions: []string{"确认错误码"}},
		Evidence:     &application.EvidencePolicy{CapabilityID: "thermal-capability", ManifestID: "manifest-v3", Brand: "Creality", Model: "Ender-3 V2", FirmwareFamily: "klipper", KnowledgeLayer: "exact_model", RequiredCitationCount: 1, Selectors: []application.EvidenceSelector{{SourceID: "source-1", Revision: "rev-1", ChunkID: "chunk-1", ChunkSHA256: strings.Repeat("a", 64)}}},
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
		response := validPiResultResponse(runID, sessionID, documentID, revisionID)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()

	runner, err := NewPiHTTPRunner(HTTPRunnerOptions{BaseURL: server.URL, SharedSecret: "shared"})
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
	if received.Context.Turn != 2 || received.Context.ConfirmedIntent != "thermal_scope" || received.EvidencePolicy == nil || received.EvidencePolicy.Brand != "Creality" || received.EvidencePolicy.FirmwareFamily != "klipper" || received.EvidencePolicy.Selectors[0].ChunkID != "chunk-1" {
		t.Fatalf("agent request context/evidence = %#v", received)
	}
	if value.Result.Summary == "" || len(value.Result.Citations) != 1 {
		t.Fatalf("agent result = %#v", value.Result)
	}
}

func TestPiHTTPRunnerUsesV2ContractAndMapsDiagnostic(t *testing.T) {
	runID := uuid.MustParse("00000000-0000-4000-8000-000000000201")
	sessionID := uuid.MustParse("00000000-0000-4000-8000-000000000202")
	actorID := uuid.MustParse("00000000-0000-4000-8000-000000000203")
	deviceID := uuid.MustParse("00000000-0000-4000-8000-000000000204")
	documentID := uuid.MustParse("00000000-0000-4000-8000-000000000205")
	revisionID := uuid.MustParse("00000000-0000-4000-8000-000000000206")
	request := application.AgentRunRequest{
		RunID: runID, Actor: identityForTest(actorID), Session: diagnosis.Session{ID: sessionID, DeviceID: deviceID},
		Device: device.Device{ID: deviceID, Brand: "Creality", Model: "Ender-3 V2"}, Question: "temperature error",
		Deadline: time.Now().UTC().Add(time.Minute), SessionToken: "session-token",
	}
	var received agentRequestWire
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != agentRunPath {
			t.Fatalf("path = %q", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Fatal(err)
		}
		response := validPiResultResponse(runID, sessionID, documentID, revisionID)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()
	runner, err := NewPiHTTPRunner(HTTPRunnerOptions{BaseURL: server.URL, SharedSecret: "shared", Provider: "pi", Model: "deepseek-chat"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := runner.Run(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if received.SchemaVersion != "agent.request.v3" {
		t.Fatalf("request schema = %q", received.SchemaVersion)
	}
	if result.Result.Summary == "" || len(result.Result.Citations) != 1 || result.Provider != "pi" {
		t.Fatalf("result = %#v", result)
	}
	if result.OrchestrationVersion != "pi-single.v2" || result.SafetyPolicyVersion != "device-safety.v1" || result.ModelCalls != 10 || result.ToolCalls != 1 {
		t.Fatalf("pi metadata = %#v", result)
	}
	if result.ToolTurns != 8 || result.CachedToolCalls != 0 || result.DeferredToolCalls != 7 || result.CancellationReason != "" {
		t.Fatalf("pi execution metadata = %#v", result)
	}
}

func TestPiHTTPRunnerSerializesEmptyConversationListsAsArrays(t *testing.T) {
	runID, sessionID, actorID, deviceID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	request := application.AgentRunRequest{
		RunID: runID, Actor: identityForTest(actorID), Session: diagnosis.Session{ID: sessionID, DeviceID: deviceID},
		Device: device.Device{ID: deviceID, Brand: "Voron", Model: "V2.4"}, Question: "Voron V2.4 的 Klipper 配置文件如何组织？",
		Deadline: time.Now().UTC().Add(time.Minute), SessionToken: "session-token",
	}
	var received agentRequestWire
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Fatal(err)
		}
		response := validPiResultResponse(runID, sessionID, uuid.New(), uuid.New())
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()

	runner, err := NewPiHTTPRunner(HTTPRunnerOptions{BaseURL: server.URL, SharedSecret: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Run(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if received.Context.ConfirmedFacts == nil || received.Context.OutstandingQuestions == nil {
		t.Fatalf("empty conversation lists must be JSON arrays, got %#v", received.Context)
	}
}

func TestPiHTTPRunnerRejectsRoutedSpecialistContributions(t *testing.T) {
	runID, sessionID := uuid.New(), uuid.New()
	request := application.AgentRunRequest{RunID: runID, Session: diagnosis.Session{ID: sessionID}, Device: device.Device{ID: uuid.New()}, Actor: identityForTest(uuid.New()), Question: "compare", Deadline: time.Now().Add(time.Minute), SessionToken: "session"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		response := validPiResultResponse(runID, sessionID, uuid.New(), uuid.New())
		response["route"] = "team"
		response["contributions"] = []map[string]any{
			{"role": "manual_researcher", "status": "completed", "claimSummaries": []string{"manual"}, "citationIndexes": []int{0}, "conflicts": []string{}, "missingInformation": []string{}, "toolSummaries": []map[string]any{}, "usage": map[string]any{"modelCalls": 1, "toolCalls": 1}},
			{"role": "case_researcher", "status": "partial", "claimSummaries": []string{"case"}, "citationIndexes": []int{0}, "conflicts": []string{}, "missingInformation": []string{}, "toolSummaries": []map[string]any{}, "usage": map[string]any{"modelCalls": 1, "toolCalls": 1}},
		}
		response["usage"].(map[string]any)["orchestrationVersion"] = "pi-routed.v1"
		response["usage"].(map[string]any)["modelCalls"] = 5
		response["usage"].(map[string]any)["toolCalls"] = 1
		response["usage"].(map[string]any)["toolTurns"] = 1
		setResultHash(response)
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()
	runner, err := NewPiHTTPRunner(HTTPRunnerOptions{BaseURL: server.URL, SharedSecret: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Run(context.Background(), request); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("routed result error = %v", err)
	}
}

func TestPiHTTPRunnerRejectsInvalidV2UsageAndVersionMetadata(t *testing.T) {
	runID := uuid.New()
	sessionID := uuid.New()
	request := application.AgentRunRequest{
		RunID: runID, Session: diagnosis.Session{ID: sessionID}, Device: device.Device{ID: uuid.New()},
		Actor: identityForTest(uuid.New()), Question: "temperature error", Deadline: time.Now().Add(time.Minute), SessionToken: "session",
	}
	tests := []struct {
		name   string
		mutate func(map[string]any)
		rehash bool
	}{
		{name: "hash mismatch", mutate: func(value map[string]any) { value["route"] = "handoff" }},
		{name: "uppercase result hash", mutate: func(value map[string]any) { value["resultHash"] = strings.ToUpper(value["resultHash"].(string)) }},
		{name: "unknown field", rehash: true, mutate: func(value map[string]any) { value["unexpected"] = true }},
		{name: "too many model calls", rehash: true, mutate: mutatePiUsage("modelCalls", 11)},
		{name: "too many tool calls", rehash: true, mutate: mutatePiUsage("toolCalls", 11)},
		{name: "too many tool turns", rehash: true, mutate: mutatePiUsage("toolTurns", 9)},
		{name: "too many cached tool calls", rehash: true, mutate: mutatePiUsage("cachedToolCalls", 9)},
		{name: "too many deferred calls", rehash: true, mutate: mutatePiUsage("deferredToolCalls", 65)},
		{name: "tool calls exceed turns", rehash: true, mutate: func(value map[string]any) {
			usage := value["usage"].(map[string]any)
			usage["toolCalls"] = 9
			usage["toolTurns"] = 8
		}},
		{name: "real and cached calls exceed turns", rehash: true, mutate: func(value map[string]any) {
			usage := value["usage"].(map[string]any)
			usage["toolCalls"] = 1
			usage["cachedToolCalls"] = 8
			usage["toolTurns"] = 8
		}},
		{name: "tool turns exceed models", rehash: true, mutate: func(value map[string]any) {
			usage := value["usage"].(map[string]any)
			usage["modelCalls"] = 7
			usage["toolTurns"] = 8
		}},
		{name: "negative tokens", rehash: true, mutate: mutatePiUsage("inputTokens", -1)},
		{name: "blank cancellation", rehash: true, mutate: mutatePiUsage("cancellationReason", "")},
		{name: "padded cancellation", rehash: true, mutate: mutatePiUsage("cancellationReason", " runtime_timeout ")},
		{name: "long cancellation", rehash: true, mutate: mutatePiUsage("cancellationReason", strings.Repeat("x", 121))},
		{name: "unknown cancellation", rehash: true, mutate: mutatePiUsage("cancellationReason", "dependency_unavailable")},
		{name: "cancellation differs from handoff", rehash: true, mutate: func(value map[string]any) {
			value["route"] = "handoff"
			diagnostic := value["diagnostic"].(map[string]any)
			diagnostic["shouldEscalate"] = true
			diagnostic["handoffReason"] = "runtime_timeout"
			value["safetyDecision"] = map[string]any{"decision": "handoff", "reasonCodes": []string{"runtime_timeout"}, "policyVersion": "device-safety.v1"}
			value["usage"].(map[string]any)["cancellationReason"] = "mcp_timeout"
		}},
		{name: "completed route cancellation", rehash: true, mutate: mutatePiUsage("cancellationReason", "runtime_timeout")},
		{name: "completed route zero model calls", rehash: true, mutate: func(value map[string]any) {
			usage := value["usage"].(map[string]any)
			usage["modelCalls"] = 0
			usage["toolCalls"] = 0
			usage["toolTurns"] = 0
		}},
		{name: "completed route escalates", rehash: true, mutate: func(value map[string]any) {
			diagnostic := value["diagnostic"].(map[string]any)
			diagnostic["shouldEscalate"] = true
			diagnostic["handoffReason"] = "no_evidence"
		}},
		{name: "handoff route without handoff metadata", rehash: true, mutate: func(value map[string]any) { value["route"] = "handoff" }},
		{name: "nonempty single-stage contributions", rehash: true, mutate: func(value map[string]any) { value["contributions"] = []any{map[string]any{"role": "future"}} }},
		{name: "team route is retired", rehash: true, mutate: func(value map[string]any) { value["route"] = "team" }},
		{name: "old orchestration", rehash: true, mutate: mutatePiUsage("orchestrationVersion", "pi-single.v1")},
		{name: "wrong usage safety policy", rehash: true, mutate: mutatePiUsage("safetyPolicyVersion", "device-safety.v2")},
		{name: "missing tool parameter hash", rehash: true, mutate: func(value map[string]any) {
			value["toolSummaries"].([]map[string]any)[0]["parameterHash"] = nil
		}},
		{name: "uppercase tool parameter hash", rehash: true, mutate: func(value map[string]any) {
			value["toolSummaries"].([]map[string]any)[0]["parameterHash"] = strings.Repeat("A", 64)
		}},
		{name: "deferred call persisted as tool summary", rehash: true, mutate: func(value map[string]any) {
			value["toolSummaries"].([]map[string]any)[0]["errorClass"] = "tool_call_deferred"
		}},
		{name: "summary count exceeds attempted calls", rehash: true, mutate: func(value map[string]any) {
			value["usage"].(map[string]any)["toolCalls"] = 0
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := validPiResultResponse(runID, sessionID, uuid.New(), uuid.New())
			test.mutate(response)
			if test.rehash {
				setResultHash(response)
			}
			body, err := json.Marshal(response)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := decodePiAgentResult(body, request); !errors.Is(err, domain.ErrConflict) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestPiDecoderRequiresEveryV2UsageField(t *testing.T) {
	runID := uuid.New()
	sessionID := uuid.New()
	request := application.AgentRunRequest{RunID: runID, Session: diagnosis.Session{ID: sessionID}}
	for _, field := range []string{
		"modelCalls", "toolCalls", "toolTurns", "cachedToolCalls", "deferredToolCalls", "cancellationReason", "orchestrationVersion",
		"safetyPolicyVersion", "inputTokens", "outputTokens", "estimatedCostUsd", "durationMs",
	} {
		t.Run(field, func(t *testing.T) {
			response := validPiResultResponse(runID, sessionID, uuid.New(), uuid.New())
			delete(response["usage"].(map[string]any), field)
			setResultHash(response)
			body, err := json.Marshal(response)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := decodePiAgentResult(body, request); !errors.Is(err, domain.ErrConflict) {
				t.Fatalf("missing %s error = %v", field, err)
			}
		})
	}
	for _, field := range []string{
		"modelCalls", "toolCalls", "toolTurns", "cachedToolCalls", "deferredToolCalls", "inputTokens", "outputTokens", "estimatedCostUsd", "durationMs",
	} {
		t.Run(field+" null", func(t *testing.T) {
			response := validPiResultResponse(runID, sessionID, uuid.New(), uuid.New())
			response["usage"].(map[string]any)[field] = nil
			setResultHash(response)
			body, err := json.Marshal(response)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := decodePiAgentResult(body, request); !errors.Is(err, domain.ErrConflict) {
				t.Fatalf("null %s error = %v", field, err)
			}
		})
	}
}

func TestPiDecoderRequiresEveryNestedV2Field(t *testing.T) {
	runID := uuid.New()
	sessionID := uuid.New()
	request := application.AgentRunRequest{RunID: runID, Session: diagnosis.Session{ID: sessionID}}
	groups := []struct {
		name        string
		target      func(map[string]any) map[string]any
		fields      []string
		nonNullable []string
	}{
		{name: "top", target: func(value map[string]any) map[string]any { return value }, fields: []string{
			"schemaVersion", "agentRunId", "sessionId", "route", "diagnostic", "contributions", "safetyDecision", "usage", "toolSummaries",
		}, nonNullable: []string{"schemaVersion", "agentRunId", "sessionId", "route", "diagnostic", "contributions", "safetyDecision", "usage", "toolSummaries"}},
		{name: "diagnostic", target: func(value map[string]any) map[string]any { return value["diagnostic"].(map[string]any) }, fields: []string{
			"summary", "evidence", "steps", "userSteps", "professionalSteps", "risks", "uncertainty", "missingInformation", "shouldEscalate", "handoffReason", "citations",
		}, nonNullable: []string{"summary", "evidence", "steps", "userSteps", "professionalSteps", "risks", "uncertainty", "missingInformation", "shouldEscalate", "citations"}},
		{name: "safety", target: func(value map[string]any) map[string]any { return value["safetyDecision"].(map[string]any) }, fields: []string{
			"decision", "reasonCodes", "policyVersion",
		}, nonNullable: []string{"decision", "reasonCodes", "policyVersion"}},
		{name: "tool summary", target: func(value map[string]any) map[string]any { return value["toolSummaries"].([]map[string]any)[0] }, fields: []string{
			"toolName", "status", "parameterHash", "durationMs", "citationCount", "errorClass", "resultSummary",
		}, nonNullable: []string{"toolName", "status", "parameterHash", "durationMs", "citationCount"}},
		{name: "citation", target: func(value map[string]any) map[string]any {
			return value["diagnostic"].(map[string]any)["citations"].([]map[string]any)[0]
		}, fields: []string{
			"documentId", "revisionId", "title", "section", "sourceUrl", "excerpt", "knowledgeLayer", "firmwareFamilies", "firmwareVersions",
		}, nonNullable: []string{"documentId", "revisionId", "title", "section", "sourceUrl", "excerpt", "knowledgeLayer", "firmwareFamilies", "firmwareVersions"}},
	}
	for _, group := range groups {
		for _, field := range group.fields {
			t.Run(group.name+" missing "+field, func(t *testing.T) {
				response := validPiResultResponse(runID, sessionID, uuid.New(), uuid.New())
				delete(group.target(response), field)
				setResultHash(response)
				body, _ := json.Marshal(response)
				if _, err := decodePiAgentResult(body, request); !errors.Is(err, domain.ErrConflict) {
					t.Fatalf("missing %s.%s error = %v", group.name, field, err)
				}
			})
		}
		for _, field := range group.nonNullable {
			t.Run(group.name+" null "+field, func(t *testing.T) {
				response := validPiResultResponse(runID, sessionID, uuid.New(), uuid.New())
				group.target(response)[field] = nil
				setResultHash(response)
				body, _ := json.Marshal(response)
				if _, err := decodePiAgentResult(body, request); !errors.Is(err, domain.ErrConflict) {
					t.Fatalf("null %s.%s error = %v", group.name, field, err)
				}
			})
		}
	}
	t.Run("top missing resultHash", func(t *testing.T) {
		response := validPiResultResponse(runID, sessionID, uuid.New(), uuid.New())
		delete(response, "resultHash")
		body, _ := json.Marshal(response)
		if _, err := decodePiAgentResult(body, request); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("missing resultHash error = %v", err)
		}
	})
}

func TestPiHTTPRunnerDoesNotCountDeniedSummariesAsRealToolCalls(t *testing.T) {
	runID := uuid.New()
	sessionID := uuid.New()
	request := application.AgentRunRequest{
		RunID: runID, Session: diagnosis.Session{ID: sessionID}, Device: device.Device{ID: uuid.New()},
		Actor: identityForTest(uuid.New()), Question: "temperature error", Deadline: time.Now().Add(time.Minute), SessionToken: "session",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		response := validPiResultResponse(runID, sessionID, uuid.New(), uuid.New())
		response["usage"].(map[string]any)["toolCalls"] = 0
		response["toolSummaries"] = []map[string]any{{
			"toolName": "search_knowledge", "status": "denied", "parameterHash": strings.Repeat("b", 64), "durationMs": 0,
			"citationCount": 0, "errorClass": "policy_denied", "resultSummary": nil,
		}}
		setResultHash(response)
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()
	runner, err := NewPiHTTPRunner(HTTPRunnerOptions{BaseURL: server.URL, SharedSecret: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := runner.Run(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if result.ToolCalls != 0 {
		t.Fatalf("tool calls = %d, want 0 attempted MCP calls", result.ToolCalls)
	}
}

func TestPiDecoderAcceptsHardDeadlinePrefixWithoutFinishedToolSummary(t *testing.T) {
	runID := uuid.New()
	sessionID := uuid.New()
	request := application.AgentRunRequest{RunID: runID, Session: diagnosis.Session{ID: sessionID}}
	response := validPiResultResponse(runID, sessionID, uuid.New(), uuid.New())
	response["route"] = "handoff"
	diagnostic := response["diagnostic"].(map[string]any)
	diagnostic["shouldEscalate"] = true
	diagnostic["handoffReason"] = "runtime_timeout"
	diagnostic["citations"] = []map[string]any{}
	response["safetyDecision"] = map[string]any{"decision": "handoff", "reasonCodes": []string{"runtime_timeout"}, "policyVersion": "device-safety.v1"}
	response["usage"].(map[string]any)["cancellationReason"] = "runtime_timeout"
	response["toolSummaries"] = []map[string]any{}
	setResultHash(response)
	body, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	result, err := decodePiAgentResult(body, request)
	if err != nil {
		t.Fatal(err)
	}
	if result.ToolCalls != 1 {
		t.Fatalf("tool calls = %d, want 1", result.ToolCalls)
	}
}

func TestPiDecoderRestrictsIncompleteToolSummariesToHardDeadline(t *testing.T) {
	runID := uuid.New()
	sessionID := uuid.New()
	request := application.AgentRunRequest{RunID: runID, Session: diagnosis.Session{ID: sessionID}}
	tests := []struct {
		name               string
		route              string
		handoffReason      any
		cancellationReason any
		shouldEscalate     bool
		decision           string
	}{
		{name: "single", route: "single", handoffReason: nil, cancellationReason: nil, decision: "allow"},
		{name: "no evidence", route: "handoff", handoffReason: "no_evidence", cancellationReason: nil, shouldEscalate: true, decision: "handoff"},
		{name: "runtime unavailable", route: "handoff", handoffReason: "runtime_unavailable", cancellationReason: nil, shouldEscalate: true, decision: "handoff"},
		{name: "mcp timeout", route: "handoff", handoffReason: "mcp_timeout", cancellationReason: "mcp_timeout", shouldEscalate: true, decision: "handoff"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := validPiResultResponse(runID, sessionID, uuid.New(), uuid.New())
			response["route"] = test.route
			diagnostic := response["diagnostic"].(map[string]any)
			diagnostic["shouldEscalate"] = test.shouldEscalate
			diagnostic["handoffReason"] = test.handoffReason
			if test.route == "handoff" {
				diagnostic["citations"] = []map[string]any{}
			}
			reasonCodes := []string{}
			if reason, ok := test.handoffReason.(string); ok {
				reasonCodes = []string{reason}
			}
			response["safetyDecision"] = map[string]any{"decision": test.decision, "reasonCodes": reasonCodes, "policyVersion": "device-safety.v1"}
			response["usage"].(map[string]any)["cancellationReason"] = test.cancellationReason
			response["toolSummaries"] = []map[string]any{}
			setResultHash(response)
			body, err := json.Marshal(response)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := decodePiAgentResult(body, request); !errors.Is(err, domain.ErrConflict) {
				t.Fatalf("incomplete summary error = %v", err)
			}
		})
	}

	t.Run("runtime timeout summary overflow", func(t *testing.T) {
		response := validPiResultResponse(runID, sessionID, uuid.New(), uuid.New())
		response["route"] = "handoff"
		diagnostic := response["diagnostic"].(map[string]any)
		diagnostic["shouldEscalate"] = true
		diagnostic["handoffReason"] = "runtime_timeout"
		diagnostic["citations"] = []map[string]any{}
		response["safetyDecision"] = map[string]any{"decision": "handoff", "reasonCodes": []string{"runtime_timeout"}, "policyVersion": "device-safety.v1"}
		usage := response["usage"].(map[string]any)
		usage["cancellationReason"] = "runtime_timeout"
		usage["toolCalls"] = 0
		setResultHash(response)
		body, err := json.Marshal(response)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decodePiAgentResult(body, request); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("summary overflow error = %v", err)
		}
	})
}

func TestHTTPRunnerRejectsMissingTokenAndInvalidResponses(t *testing.T) {
	runner, err := NewPiHTTPRunner(HTTPRunnerOptions{BaseURL: "http://127.0.0.1:18090", SharedSecret: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	request := application.AgentRunRequest{RunID: uuid.New(), Session: diagnosis.Session{ID: uuid.New()}, Device: device.Device{ID: uuid.New()}, Actor: identityForTest(uuid.New()), Question: "x", Deadline: time.Now().Add(time.Minute)}
	if _, err := runner.Run(context.Background(), request); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("missing session token error = %v", err)
	}
	for _, baseURL := range []string{"file:///tmp/agent", "https://localhost", "http://user:pass@localhost", "http://localhost?token=secret", "http://192.168.1.10:18090", "http://localhost/internal"} {
		if _, err := NewPiHTTPRunner(HTTPRunnerOptions{BaseURL: baseURL, SharedSecret: "shared"}); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("invalid base URL %q error = %v", baseURL, err)
		}
	}
}

func TestPiHTTPRunnerDoesNotFollowRedirectsWithInternalCredentials(t *testing.T) {
	targetCalls := 0
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		targetCalls++
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer source.Close()
	runner, err := NewPiHTTPRunner(HTTPRunnerOptions{BaseURL: source.URL, SharedSecret: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	request := application.AgentRunRequest{
		RunID: uuid.New(), Session: diagnosis.Session{ID: uuid.New()}, Device: device.Device{ID: uuid.New()},
		Actor: identityForTest(uuid.New()), Question: "temperature error", Deadline: time.Now().Add(time.Minute), SessionToken: "session",
	}
	if _, err := runner.Run(context.Background(), request); !errors.Is(err, domain.ErrDependency) {
		t.Fatalf("redirect response error = %v", err)
	}
	if targetCalls != 0 {
		t.Fatalf("redirect target received %d request(s)", targetCalls)
	}
}

func TestPiHTTPRunnerRejectsHashUnknownFieldsAndUnsafeSteps(t *testing.T) {
	runID := uuid.New()
	sessionID := uuid.New()
	documentID := uuid.New()
	revisionID := uuid.New()
	request := application.AgentRunRequest{RunID: runID, Session: diagnosis.Session{ID: sessionID}, Device: device.Device{ID: uuid.New()}, Actor: identityForTest(uuid.New()), Question: "x", Deadline: time.Now().Add(time.Minute), SessionToken: "session"}
	mode := "hash"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		response := validPiResultResponse(runID, sessionID, documentID, revisionID)
		switch mode {
		case "hash":
			response["diagnostic"].(map[string]any)["summary"] = "tampered"
		case "unknown":
			response["unexpected"] = true
		case "unsafe":
			response["diagnostic"].(map[string]any)["steps"] = []string{"关闭热保护并继续打印"}
			setResultHash(response)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()
	runner, err := NewPiHTTPRunner(HTTPRunnerOptions{BaseURL: server.URL, SharedSecret: "shared"})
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
	body := []byte("{\"resultHash\":\"ignored\",\"summary\":\"summary <safe> & quoted\",\"unicode\":\"line\\u2028paragraph\\u2029end\",\"citations\":[{\"revisionId\":\"revision\",\"documentId\":\"document\"}]}")
	canonical, err := canonicalAgentPayload(body)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"citations":[{"documentId":"document","revisionId":"revision"}],"summary":"summary <safe> & quoted","unicode":"line\u2028paragraph\u2029end"}`
	if string(canonical) != want {
		t.Fatalf("canonical payload = %s, want %s", canonical, want)
	}
}

func TestCanonicalAgentPayloadMatchesTypeScriptOrdinalGolden(t *testing.T) {
	body := []byte(`{"a":{"z":"中文😀","A":["é",2]},"Z":"line\u2028end","resultHash":"ignored"}`)
	canonical, err := canonicalAgentPayload(body)
	if err != nil {
		t.Fatal(err)
	}
	wantCanonical := `{"Z":"line\u2028end","a":{"A":["é",2],"z":"中文😀"}}`
	if string(canonical) != wantCanonical {
		t.Fatalf("canonical = %s, want %s", canonical, wantCanonical)
	}
	sum := sha256.Sum256(canonical)
	if got, want := hex.EncodeToString(sum[:]), "ee4ffd40bfeec7badb7199a9a71689096464c8dfa741afb5594a80acb70598ec"; got != want {
		t.Fatalf("hash = %s, want %s", got, want)
	}
}

func TestPiDecoderRejectsAnUnpairedJSONSurrogate(t *testing.T) {
	runID := uuid.New()
	sessionID := uuid.New()
	request := application.AgentRunRequest{RunID: runID, Session: diagnosis.Session{ID: sessionID}}
	response := validPiResultResponse(runID, sessionID, uuid.New(), uuid.New())
	body, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	body = bytes.Replace(body, []byte(`"summary":"需要依据固定版本资料继续确认。"`), []byte(`"summary":"bad\ud800"`), 1)
	if err := validateNoUnpairedJSONSurrogates(body); err == nil {
		t.Fatal("unpaired surrogate scanner accepted invalid JSON string")
	}
	if err := validateNoUnpairedJSONSurrogates([]byte(`{"summary":"valid\ud83d\ude00"}`)); err != nil {
		t.Fatalf("paired surrogate rejected: %v", err)
	}
	if _, err := decodePiAgentResult(body, request); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("unpaired surrogate error = %v", err)
	}
}

func validPiResultResponse(runID, sessionID, documentID, revisionID uuid.UUID) map[string]any {
	value := map[string]any{
		"schemaVersion": "agent.result.v2", "agentRunId": runID, "sessionId": sessionID, "route": "single",
		"diagnostic": map[string]any{
			"summary": "需要依据固定版本资料继续确认。", "evidence": []string{"资料中存在相关检查项。"},
			"steps": []string{"停止继续打印并等待设备冷却。"}, "userSteps": []string{}, "professionalSteps": []string{},
			"risks": []string{"热端可能仍处于高温状态。"}, "uncertainty": []string{"尚未确认设备是否改装。"},
			"missingInformation": []string{}, "shouldEscalate": false, "handoffReason": nil,
			"citations": []map[string]any{{"documentId": documentID, "revisionId": revisionID, "title": "Ender-3 V2", "section": "Thermal", "sourceUrl": "https://docs.example.test/ender-3-v2", "excerpt": "thermal path", "knowledgeLayer": "exact_model", "firmwareFamilies": []string{}, "firmwareVersions": []string{}}},
		},
		"contributions":  []any{},
		"safetyDecision": map[string]any{"decision": "allow", "reasonCodes": []string{}, "policyVersion": "device-safety.v1"},
		"usage": map[string]any{
			"modelCalls": 10, "toolCalls": 1, "toolTurns": 8, "cachedToolCalls": 0, "deferredToolCalls": 7, "cancellationReason": nil,
			"orchestrationVersion": "pi-single.v2", "safetyPolicyVersion": "device-safety.v1",
			"inputTokens": 10, "outputTokens": 20, "estimatedCostUsd": 0.001, "durationMs": 50,
		},
		"toolSummaries": []map[string]any{{"toolName": "search_knowledge", "status": "success", "parameterHash": strings.Repeat("a", 64), "durationMs": 10, "citationCount": 1, "errorClass": nil, "resultSummary": "items=1"}},
		"resultHash":    "",
	}
	setResultHash(value)
	return value
}

func mutatePiUsage(key string, value any) func(map[string]any) {
	return func(response map[string]any) {
		response["usage"].(map[string]any)[key] = value
	}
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

func TestPiHTTPRunnerSerializesClarificationFollowUp(t *testing.T) {
	fixture, err := os.ReadFile("testdata/agent-request-v3-clarification.json")
	if err != nil {
		t.Fatal(err)
	}
	var expected map[string]any
	if err := json.Unmarshal(fixture, &expected); err != nil {
		t.Fatal(err)
	}

	runID := uuid.MustParse("10000000-0000-4000-8000-000000000001")
	sessionID := uuid.MustParse("10000000-0000-4000-8000-000000000002")
	deviceID := uuid.MustParse("10000000-0000-4000-8000-000000000004")
	request := application.AgentRunRequest{
		RunID: runID, Actor: identityForTest(uuid.MustParse("10000000-0000-4000-8000-000000000003")),
		Session:  diagnosis.Session{ID: sessionID, DeviceID: deviceID},
		Device:   device.Device{ID: deviceID, Brand: "Voron", Model: "V2.4"},
		Question: "确认使用 Klipper，请说明配置文件如何组织。",
		Context: application.ConversationContext{
			Turn: 1, ConfirmedIntent: "configuration_organization", CapabilityID: "voron-config",
			CapabilityStatus:     "needs_clarification",
			ConfirmedFacts:       []string{strings.Repeat("🛠", 121)},
			OutstandingQuestions: []string{"", strings.Repeat("追", 241), "请确认当前固件。"},
		},
		Evidence: &application.EvidencePolicy{
			CapabilityID: "voron-config", ManifestID: "exp3-scope-revision-v1",
			Brand: "Voron", Model: "V2.4", FirmwareFamily: "klipper", KnowledgeLayer: "exact_model",
			ScopeMode: application.EvidenceScopeModeScopeRevision, RequiredCitationCount: 1,
			Selectors: []application.EvidenceSelector{
				{SourceID: "voron-v24-configuration-docs", Revision: "rev-1"},
				{SourceID: "voron-v24-startup-docs", Revision: "rev-2"},
			},
		},
		Deadline: time.Date(2030, 1, 1, 0, 0, 0, 123456789, time.UTC), SessionToken: "session-token",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var received map[string]any
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil || !reflect.DeepEqual(received, expected) {
			t.Errorf("Go follow-up wire does not match the TS fixture: %#v, %v", received, err)
		}
		_ = json.NewEncoder(w).Encode(validPiResultResponse(runID, sessionID, uuid.New(), uuid.New()))
	}))
	defer server.Close()
	runner, err := NewPiHTTPRunner(HTTPRunnerOptions{BaseURL: server.URL, SharedSecret: "shared"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Run(context.Background(), request); err != nil {
		t.Fatal(err)
	}
}

func TestPiHTTPRunnerPreservesTimeoutAndEvidenceHandoffReasons(t *testing.T) {
	for _, reason := range []string{"runtime_timeout", "mcp_timeout", "no_evidence"} {
		t.Run(reason, func(t *testing.T) {
			runID, sessionID := uuid.New(), uuid.New()
			request := application.AgentRunRequest{
				RunID: runID, Session: diagnosis.Session{ID: sessionID}, Device: device.Device{ID: uuid.New(), Brand: "Voron", Model: "V2.4"},
				Actor: identityForTest(uuid.New()), Question: "Fixture timeout", Deadline: time.Now().Add(time.Minute), SessionToken: "test-session",
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				response := validPiResultResponse(runID, sessionID, uuid.New(), uuid.New())
				response["route"] = "handoff"
				diagnostic := response["diagnostic"].(map[string]any)
				diagnostic["citations"] = []any{}
				diagnostic["shouldEscalate"], diagnostic["handoffReason"] = true, reason
				response["toolSummaries"] = []any{}
				response["safetyDecision"] = map[string]any{"decision": "handoff", "reasonCodes": []string{reason}, "policyVersion": "device-safety.v1"}
				response["usage"].(map[string]any)["toolCalls"] = 0
				if reason != "no_evidence" {
					response["usage"].(map[string]any)["cancellationReason"] = reason
				}
				setResultHash(response)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(response)
			}))
			defer server.Close()
			runner, err := NewPiHTTPRunner(HTTPRunnerOptions{BaseURL: server.URL, SharedSecret: "test-internal"})
			if err != nil {
				t.Fatal(err)
			}
			result, err := runner.Run(context.Background(), request)
			if err != nil {
				t.Fatal(err)
			}
			if !result.Result.ShouldEscalate || result.Result.HandoffReason != reason || len(result.Result.Citations) != 0 {
				t.Fatalf("lost controlled handoff reason: %+v", result.Result)
			}
		})
	}
}
