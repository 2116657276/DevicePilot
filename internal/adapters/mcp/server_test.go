package mcp_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/adapters/mcp"
	"github.com/2116657276/DevicePilot/internal/adapters/memory"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/audit"
	"github.com/2116657276/DevicePilot/internal/domain/device"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/platform"
)

type fixture struct {
	turns      *mcp.TurnRegistry
	chunkID    uuid.UUID
	chunkHash  string
	server     http.Handler
	store      *memory.Store
	actor      identity.User
	otherActor identity.User
	revisionID uuid.UUID
	deviceID   uuid.UUID
	now        time.Time
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	return newSearchFixture(t, "manual", nil)
}

func newSearchFixture(t *testing.T, documentType string, embedder application.QueryEmbedder) fixture {
	t.Helper()
	now := time.Now().UTC()
	store := memory.NewStore()
	actor := identity.User{ID: uuid.New(), Role: identity.RoleAdmin}
	otherActor := identity.User{ID: uuid.New(), Role: identity.RoleCustomer}
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store: store, Objects: memory.NewObjectStore(), Clock: fixedClock{now: now}, IDs: platform.RandomIDs{}, QueryEmbedder: embedder,
	})
	if err != nil {
		t.Fatalf("new knowledge service: %v", err)
	}
	tools, err := application.NewKnowledgeTools(store, service, store, fixedClock{now: now}, platform.RandomIDs{})
	if err != nil {
		t.Fatalf("new knowledge tools: %v", err)
	}
	turns := &mcp.TurnRegistry{}
	handler, err := mcp.NewServer(mcp.Options{
		Tools: tools, Turns: turns,
		Authenticate: func(_ context.Context, token string) (identity.User, error) {
			if token == "test-token" {
				return actor, nil
			}
			return identity.User{}, domain.ErrUnauthorized
		},
		Now:                  func() time.Time { return now },
		AllowedOrigins:       []string{"https://agent.example"},
		InternalSharedSecret: "external-secret",
	})
	if err != nil {
		t.Fatalf("new MCP server: %v", err)
	}

	content := []byte("MINTEMP temperature safety: stop the device before inspection")
	reviewedAt := now
	registered, err := service.RegisterSource(context.Background(), application.RegisterKnowledgeSourceCommand{
		Actor: actor, SourceID: "mcp-fixture", Title: "MCP fixture", Publisher: "Fixture publisher",
		CanonicalURL: "https://example.test/mcp-fixture", RetrievedAt: now, Revision: "v1", License: "CC BY",
		AllowedUse: "index and cite", DeclaredSHA256: hashBytes(content), ApplicableBrands: []string{"Creality"},
		ApplicableModels: []string{"Ender-3 V2"}, ApplicableFirmwareFamilies: []string{"marlin"}, DocumentType: documentType, Language: "en", Visibility: knowledge.VisibilityPublic,
		ReviewStatus: knowledge.ReviewApproved, ReviewerID: &actor.ID, ReviewedAt: &reviewedAt, ContentType: "text/plain", Content: content,
	})
	if err != nil {
		t.Fatalf("register source: %v", err)
	}
	if err := service.StartRevision(context.Background(), actor, registered.Revision.ID); err != nil {
		t.Fatalf("start revision: %v", err)
	}
	page := 12
	chunk := knowledge.Chunk{ID: uuid.New(), RevisionID: registered.Revision.ID, ChunkIndex: 0, Title: "Temperature safety", Section: "Thermal Protection", Page: &page, Content: string(content), ContentHash: hashBytes(content), Language: "en", ParserVersion: "docling-test-1"}
	parsed := knowledge.ParsedDocument{
		RevisionID: registered.Revision.ID, ContentSHA256: registered.Revision.ContentSHA256, ParserVersion: "docling-test-1",
		Quality: knowledge.QualityReport{Pages: 1, ModelMatched: true, LicenseRegistered: true}, Chunks: []knowledge.Chunk{chunk},
		Embeddings: []knowledge.Embedding{{ChunkID: chunk.ID, Model: "BAAI/bge-m3", ModelVersion: "test-v1", Dimensions: 1024, Vector: make([]float32, 1024), BatchID: "mcp-batch", Normalized: true, CreatedAt: now}},
	}
	if err := service.CommitParsedRevision(context.Background(), actor, registered.Revision.ID, parsed); err != nil {
		t.Fatalf("commit revision: %v", err)
	}

	dev, err := device.New(uuid.New(), actor.ID, "Creality", "Ender-3 V2", "SECRET-1234", "2026-01-02", "internal notes must be summarized", now)
	if err != nil {
		t.Fatalf("new device: %v", err)
	}
	if err := store.CreateUser(context.Background(), actor, "test-password-hash", audit.Entry{ID: uuid.New(), ActorID: actor.ID, ActorRole: actor.Role, ObjectType: "user", ObjectID: actor.ID, Action: "fixture", DataVersion: "v1", CreatedAt: now}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	if err := store.CreateDevice(context.Background(), dev, audit.Entry{ID: uuid.New(), ActorID: actor.ID, ActorRole: actor.Role, ObjectType: "device", ObjectID: dev.ID, Action: "create", DataVersion: "v1", CreatedAt: now}); err != nil {
		t.Fatalf("create device: %v", err)
	}
	return fixture{turns: turns, chunkID: chunk.ID, chunkHash: chunk.ContentHash, server: handler, store: store, actor: actor, otherActor: otherActor, revisionID: registered.Revision.ID, deviceID: dev.ID, now: now}
}

func TestServerRejectsMissingOrInvalidExternalEgressAuthorization(t *testing.T) {
	fixture := newFixture(t)
	body := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for name, headers := range map[string]string{
		"missing-secret": "",
		"wrong-secret":   "wrong",
	} {
		t.Run(name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
			request.Header.Set("Authorization", "Bearer test-token")
			request.Header.Set("Accept", "application/json")
			request.Header.Set("X-DevicePilot-External-Egress", "approved-sources")
			if headers != "" {
				request.Header.Set("X-Internal-Shared-Secret", headers)
			}
			fixture.server.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusForbidden {
				t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestServerExternalEgressUsesCatalogModelScopeFence(t *testing.T) {
	fixture := newFixture(t)
	recorder := httptest.NewRecorder()
	arguments := fixture.commonArguments()
	arguments["query"] = "temperature safety"
	arguments["brand"] = "Creality"
	arguments["model"] = "Ender-3 V2"
	arguments["top_k"] = 5
	envelope := map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": "search_knowledge", "arguments": arguments}}
	data, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(data)))
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("X-DevicePilot-External-Egress", "approved-sources")
	request.Header.Set("X-Internal-Shared-Secret", "external-secret")
	fixture.server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	result := response["result"].(map[string]any)
	structured := result["structuredContent"].(map[string]any)
	if result["isError"] == true {
		t.Fatalf("approved public catalog-scoped source was rejected for external egress: %#v", result)
	}
	items, ok := structured["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("external search did not return the catalog-scoped source: %#v", result)
	}
	citations, ok := structured["citations"].([]any)
	if !ok || len(citations) != 1 {
		t.Fatalf("external search omitted the governed citation: %#v", result)
	}
	citation, ok := citations[0].(map[string]any)
	if !ok || citation["source_id"] != "mcp-fixture" {
		t.Fatalf("external search returned an unexpected citation: %#v", result)
	}
	if citation["external_processing_approved"] != true {
		t.Fatalf("catalog-scoped external citation was not marked as effectively approved: %#v", citation)
	}
}

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

func TestServerLifecycleAndReadOnlyToolDefinitions(t *testing.T) {
	fixture := newFixture(t)
	initialize := fixture.request(t, "initialize", 1, map[string]any{"protocolVersion": mcp.MCPProtocolVersion, "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "test", "version": "1"}})
	if initialize.Code != http.StatusOK {
		t.Fatalf("initialize status = %d, body = %s", initialize.Code, initialize.Body.String())
	}
	var initializeBody map[string]any
	decodeBody(t, initialize, &initializeBody)
	result := initializeBody["result"].(map[string]any)
	if result["protocolVersion"] != mcp.MCPProtocolVersion {
		t.Fatalf("protocol version = %#v", result["protocolVersion"])
	}

	list := fixture.request(t, "tools/list", 2, map[string]any{})
	var listBody map[string]any
	decodeBody(t, list, &listBody)
	tools := listBody["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 7 {
		t.Fatalf("tool count = %d", len(tools))
	}
	for _, raw := range tools {
		tool := raw.(map[string]any)
		if tool["annotations"].(map[string]any)["readOnlyHint"] != true {
			t.Fatalf("tool is not read-only: %#v", tool)
		}
		schema := tool["inputSchema"].(map[string]any)
		if schema["additionalProperties"] != false {
			t.Fatalf("tool schema permits unknown fields: %#v", schema)
		}
	}

	notification := fixture.request(t, "notifications/initialized", 0, nil)
	if notification.Code != http.StatusAccepted || notification.Body.Len() != 0 {
		t.Fatalf("initialized notification = %d %q", notification.Code, notification.Body.String())
	}
}

func TestServerNegotiatesOfficialClientProtocolDownToSupportedVersion(t *testing.T) {
	fixture := newFixture(t)
	initialize := fixture.request(t, "initialize", 1, map[string]any{
		"protocolVersion": "2025-11-25",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "official-typescript-sdk", "version": "1.30.0"},
	})
	if initialize.Code != http.StatusOK {
		t.Fatalf("initialize status = %d, body = %s", initialize.Code, initialize.Body.String())
	}
	var body map[string]any
	decodeBody(t, initialize, &body)
	result, ok := body["result"].(map[string]any)
	if !ok {
		t.Fatalf("initialize response = %#v", body)
	}
	if result["protocolVersion"] != mcp.MCPProtocolVersion {
		t.Fatalf("negotiated protocol version = %#v", result["protocolVersion"])
	}
}

func TestServerAcceptsJSONRPCBatchAndOmitsNotificationResponses(t *testing.T) {
	fixture := newFixture(t)
	body, err := json.Marshal([]map[string]any{
		{"jsonrpc": "2.0", "id": 10, "method": "ping"},
		{"jsonrpc": "2.0", "method": "notifications/initialized"},
	})
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(body)))
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Accept", "application/json")
	fixture.server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("batch status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var responses []map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &responses); err != nil {
		t.Fatal(err)
	}
	if len(responses) != 1 || responses[0]["result"].(map[string]any) == nil {
		t.Fatalf("batch responses = %#v", responses)
	}
}

func TestServerRejectsJSONRPCBatchAboveLimit(t *testing.T) {
	fixture := newFixture(t)
	values := make([]map[string]any, 0, 9)
	for index := 0; index < 9; index++ {
		values = append(values, map[string]any{"jsonrpc": "2.0", "id": index + 1, "method": "ping"})
	}
	body, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(body)))
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Accept", "application/json")
	fixture.server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("oversized batch status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	errorBody, ok := response["error"].(map[string]any)
	if !ok || int(errorBody["code"].(float64)) != -32600 {
		t.Fatalf("oversized batch error = %#v", response)
	}
}

type busyEmbedder struct{}

func (busyEmbedder) EmbedQuery(context.Context, string) (knowledge.QueryEmbedding, error) {
	return knowledge.QueryEmbedding{}, knowledge.EmbeddingQueueFull
}

func TestApprovedCaseRetrievalFallback(t *testing.T) {
	f := newSearchFixture(t, "case", busyEmbedder{})
	args := f.commonArguments()
	args["brand"], args["model"] = "Creality", "Ender-3 V2"
	args["symptoms"] = "temperature safety"
	args["top_k"] = 5
	response := f.request(t, "tools/call", 3, map[string]any{"name": "search_approved_cases", "arguments": args})
	var body struct {
		Result struct {
			StructuredContent struct{ Retrieval knowledge.Retrieval }
		}
	}
	decodeBody(t, response, &body)
	got := body.Result.StructuredContent.Retrieval
	if got.Mode != knowledge.RetrievalTextFallback || len(got.FallbackReasons) != 1 || got.FallbackReasons[0] != knowledge.EmbeddingQueueFull {
		t.Fatalf("case retrieval: %+v", got)
	}
}

func TestServerSearchReturnsCitationsAndAudits(t *testing.T) {
	fixture := newFixture(t)
	arguments := fixture.commonArguments()
	toolCallID := uuid.New()
	arguments["tool_call_id"] = toolCallID.String()
	arguments["query"] = "temperature safety"
	arguments["brand"] = "Creality"
	arguments["model"] = "Ender-3 V2"
	arguments["document_type"] = "manual"
	arguments["top_k"] = 5
	response := fixture.request(t, "tools/call", 3, map[string]any{"name": "search_knowledge", "arguments": arguments})
	var body map[string]any
	decodeBody(t, response, &body)
	toolResult := body["result"].(map[string]any)
	if toolResult["isError"] != nil {
		t.Fatalf("search returned error: %#v", toolResult)
	}
	structured := toolResult["structuredContent"].(map[string]any)
	if structured["schema_version"] != mcp.KnowledgeSchemaVersion || structured["access_filter"] != "owner_and_visibility" {
		t.Fatalf("unexpected search envelope: %#v", structured)
	}
	items := structured["items"].([]any)
	citations := structured["citations"].([]any)
	if len(items) != 1 || len(citations) != 1 {
		t.Fatalf("items=%d citations=%d", len(items), len(citations))
	}
	item := items[0].(map[string]any)
	for _, field := range []string{"chunk_id", "chunk_index", "document_id", "revision_id", "source_id", "content_hash", "source_url", "license", "parser_version"} {
		if _, ok := item[field]; !ok {
			t.Fatalf("missing citation field %q in item %#v", field, item)
		}
	}
	var auditFound bool
	for _, entry := range fixture.store.AuditEntries() {
		if entry.ToolName == "search_knowledge" {
			auditFound = true
			if entry.ParameterHash == "" || entry.ResultSummary != "hits=1" || entry.ErrorClass != "" || entry.CorrelationID != toolCallID.String() {
				t.Fatalf("unexpected search audit: %#v", entry)
			}
		}
	}
	if !auditFound {
		t.Fatal("search audit entry not found")
	}
}

func TestServerEvidencePolicySourceFilterIsAppliedBeforeReturn(t *testing.T) {
	fixture := newFixture(t)
	arguments := fixture.commonArguments()
	arguments["query"] = "temperature safety"
	arguments["brand"] = "Creality"
	arguments["model"] = "Ender-3 V2"
	arguments["top_k"] = 5
	arguments["source_id"] = "unrelated-source"
	response := fixture.request(t, "tools/call", 33, map[string]any{"name": "search_knowledge", "arguments": arguments})
	var body map[string]any
	decodeBody(t, response, &body)
	toolResult := body["result"].(map[string]any)
	if toolResult["isError"] != true || !strings.Contains(toolResult["structuredContent"].(map[string]any)["error"].(map[string]any)["code"].(string), "empty") {
		t.Fatalf("unrelated source was not filtered: %#v", toolResult)
	}
}

func TestServerResolvesAndListsCanonicalModels(t *testing.T) {
	fixture := newFixture(t)
	resolve := fixture.commonArguments()
	resolve["brand"] = "Creality"
	resolve["model"] = "Ender 3 V2"
	response := fixture.request(t, "tools/call", 31, map[string]any{"name": "resolve_device_model", "arguments": resolve})
	var body map[string]any
	decodeBody(t, response, &body)
	structured := body["result"].(map[string]any)["structuredContent"].(map[string]any)
	items := structured["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["status"] != "resolved" {
		t.Fatalf("resolution = %#v", structured)
	}

	list := fixture.commonArguments()
	list["category"] = "3d_printer"
	list["brand"] = "Creality"
	list["limit"] = 10
	response = fixture.request(t, "tools/call", 32, map[string]any{"name": "list_supported_models", "arguments": list})
	decodeBody(t, response, &body)
	structured = body["result"].(map[string]any)["structuredContent"].(map[string]any)
	if len(structured["items"].([]any)) != 1 {
		t.Fatalf("model list = %#v", structured)
	}
}

func TestServerRejectsUnknownFieldsIdentityMismatchAndExpiredDeadline(t *testing.T) {
	fixture := newFixture(t)
	unknown := fixture.commonArguments()
	unknown["query"] = "temperature"
	unknown["top_k"] = 5
	unknown["unexpected"] = true
	response := fixture.request(t, "tools/call", 4, map[string]any{"name": "search_knowledge", "arguments": unknown})
	assertToolError(t, response, "validation_error")

	mismatched := fixture.commonArguments()
	mismatched["actor_id"] = fixture.otherActor.ID.String()
	mismatched["query"] = "temperature"
	mismatched["top_k"] = 5
	response = fixture.request(t, "tools/call", 5, map[string]any{"name": "search_knowledge", "arguments": mismatched})
	assertToolError(t, response, "unauthorized")

	expired := fixture.commonArguments()
	expired["query_deadline"] = fixture.now.Add(-time.Second).Format(time.RFC3339Nano)
	expired["query"] = "temperature"
	expired["top_k"] = 5
	response = fixture.request(t, "tools/call", 6, map[string]any{"name": "search_knowledge", "arguments": expired})
	assertToolError(t, response, "timeout")
}

func TestServerSectionPageDeviceMaskAndHTTPBoundaries(t *testing.T) {
	fixture := newFixture(t)
	section := fixture.commonArguments()
	section["revision_id"] = fixture.revisionID.String()
	section["section"] = "Thermal Protection"
	section["page"] = 12
	response := fixture.request(t, "tools/call", 7, map[string]any{"name": "get_document_section", "arguments": section})
	var body map[string]any
	decodeBody(t, response, &body)
	structured := body["result"].(map[string]any)["structuredContent"].(map[string]any)
	if len(structured["items"].([]any)) != 1 {
		t.Fatalf("section result = %#v", structured)
	}

	deviceArgs := fixture.commonArguments()
	deviceArgs["device_id"] = fixture.deviceID.String()
	response = fixture.request(t, "tools/call", 8, map[string]any{"name": "get_device_context", "arguments": deviceArgs})
	if strings.Contains(response.Body.String(), "SECRET-1234") || !strings.Contains(response.Body.String(), "*******1234") {
		t.Fatalf("device result leaked or failed to mask serial: %s", response.Body.String())
	}
	var deviceBody map[string]any
	decodeBody(t, response, &deviceBody)
	deviceStructured := deviceBody["result"].(map[string]any)["structuredContent"].(map[string]any)
	deviceCitations, ok := deviceStructured["citations"].([]any)
	if !ok || deviceCitations == nil {
		t.Fatalf("device result citations must be an empty array: %#v", deviceStructured["citations"])
	}

	unauthorized := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	fixture.server.ServeHTTP(unauthorized, request)
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d", unauthorized.Code)
	}

	badOrigin := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Origin", "https://evil.example")
	fixture.server.ServeHTTP(badOrigin, request)
	if badOrigin.Code != http.StatusForbidden {
		t.Fatalf("bad origin status = %d", badOrigin.Code)
	}

	get := httptest.NewRecorder()
	fixture.server.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if get.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d", get.Code)
	}
}

func (f fixture) commonArguments() map[string]any {
	return map[string]any{
		"schema_version": mcp.KnowledgeSchemaVersion,
		"tool_call_id":   uuid.New().String(),
		"actor_id":       f.actor.ID.String(),
		"query_deadline": f.now.Add(time.Minute).Format(time.RFC3339Nano),
	}
}

func (f fixture) request(t *testing.T, method string, id int, params any) *httptest.ResponseRecorder {
	t.Helper()
	envelope := map[string]any{"jsonrpc": "2.0", "method": method}
	if id > 0 {
		envelope["id"] = id
	}
	if params != nil {
		envelope["params"] = params
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(string(data)))
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("Accept", "application/json")
	f.server.ServeHTTP(recorder, request)
	return recorder
}

func decodeBody(t *testing.T, recorder *httptest.ResponseRecorder, target any) {
	t.Helper()
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), target); err != nil {
		t.Fatalf("decode response: %v; body=%s", err, recorder.Body.String())
	}
}

func assertToolError(t *testing.T, recorder *httptest.ResponseRecorder, expected string) {
	t.Helper()
	var body map[string]any
	decodeBody(t, recorder, &body)
	result, ok := body["result"].(map[string]any)
	if !ok || result["isError"] != true {
		t.Fatalf("not a tool error: %#v", body)
	}
	structured, ok := result["structuredContent"].(map[string]any)
	if !ok {
		t.Fatalf("missing structured tool error: %#v", result)
	}
	value := structured["error"].(map[string]any)["code"]
	if value != expected {
		t.Fatalf("error code = %#v, want %q", value, expected)
	}
}

func hashBytes(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

type turnTestRunner func(context.Context, application.AgentRunRequest) (application.AgentResult, error)

func (f turnTestRunner) Run(ctx context.Context, req application.AgentRunRequest) (application.AgentResult, error) {
	return f(ctx, req)
}

func TestMCPDiagnosticTurnRestrictsSearchAndSection(t *testing.T) {
	f := newFixture(t)
	policy := application.EvidencePolicy{
		Brand: "Creality", Model: "Ender-3 V2", FirmwareFamily: "marlin",
		KnowledgeLayer: "exact_model", ScopeMode: application.EvidenceScopeModeScopeRevision,
		Selectors: []application.EvidenceSelector{{SourceID: "another-source", Revision: "v2"}, {SourceID: "mcp-fixture", Revision: "v1"}},
	}
	deadline := time.Now().Add(10 * time.Second)
	input := application.AgentRunRequest{
		RunID: uuid.New(), Actor: f.actor,
		Session: diagnosis.Session{ID: uuid.New(), DeviceID: f.deviceID},
		Device:  device.Device{ID: f.deviceID}, Evidence: &policy, Deadline: deadline, SessionToken: "test-token",
	}
	call := func(token, name string, arguments map[string]any, egress bool) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": name, "arguments": arguments}})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/internal/mcp", strings.NewReader(string(body)))
		req.Header.Set("Authorization", "Bearer "+token)
		if egress {
			req.Header.Set("X-DevicePilot-External-Egress", "approved-sources")
			req.Header.Set("X-Internal-Shared-Secret", "external-secret")
		}
		response := httptest.NewRecorder()
		f.server.ServeHTTP(response, req)
		return response
	}
	search := f.commonArguments()
	search["query"], search["brand"], search["model"], search["top_k"] = "temperature", "Creality", "Ender-3 V2", 5
	section := f.commonArguments()
	section["revision_id"], section["section"] = f.revisionID.String(), "Thermal Protection"
	var token string
	run := f.turns.Wrap(turnTestRunner(func(_ context.Context, req application.AgentRunRequest) (application.AgentResult, error) {
		token = req.SessionToken
		if token == "" || token == input.SessionToken {
			t.Fatal("Pi must only receive a turn credential")
		}
		for name, args := range map[string]map[string]any{"search_knowledge": search, "get_document_section": section} {
			response := call(token, name, args, true)
			if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), f.chunkID.String()) {
				t.Fatalf("%s did not return scoped public catalog evidence: %s", name, response.Body)
			}
		}
		search["firmware_family"] = "klipper"
		assertToolError(t, call(token, "search_knowledge", search, true), "empty_result")
		delete(search, "firmware_family")
		deviceArgs := f.commonArguments()
		deviceArgs["device_id"] = uuid.NewString()
		assertToolError(t, call(token, "get_device_context", deviceArgs, true), "forbidden")
		if response := call(token, "search_knowledge", search, false); response.Code != http.StatusUnauthorized {
			t.Fatalf("turn accepted a request without the bound egress mode: %d", response.Code)
		}
		return application.AgentResult{}, nil
	}))
	if _, err := run.Run(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if response := call(token, "search_knowledge", search, true); response.Code != http.StatusUnauthorized {
		t.Fatalf("finished turn remained active: %d", response.Code)
	}

	policy.ScopeMode = application.EvidenceScopeModeStrictChunk
	policy.Selectors = []application.EvidenceSelector{{
		SourceID: "mcp-fixture", Revision: "v1", ChunkID: f.chunkID.String(), ChunkSHA256: strings.Repeat("a", 64),
	}}
	run = f.turns.Wrap(turnTestRunner(func(_ context.Context, req application.AgentRunRequest) (application.AgentResult, error) {
		assertToolError(t, call(req.SessionToken, "search_knowledge", search, true), "empty_result")
		assertToolError(t, call(req.SessionToken, "get_document_section", section, true), "not_found")
		return application.AgentResult{}, nil
	}))
	if _, err := run.Run(context.Background(), input); err != nil {
		t.Fatal(err)
	}
}

func TestMCPDiagnosticTurnCancellationAndIsolation(t *testing.T) {
	f := newFixture(t)
	input := application.AgentRunRequest{
		RunID: uuid.New(), Actor: f.actor, Session: diagnosis.Session{ID: uuid.New(), DeviceID: f.deviceID},
		Device: device.Device{ID: f.deviceID}, Evidence: &application.EvidencePolicy{}, Deadline: time.Now().Add(10 * time.Second),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	authenticate := func(token string) int {
		req := httptest.NewRequest(http.MethodPost, "/internal/mcp", strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-DevicePilot-External-Egress", "approved-sources")
		req.Header.Set("X-Internal-Shared-Secret", "external-secret")
		response := httptest.NewRecorder()
		f.server.ServeHTTP(response, req)
		return response.Code
	}
	run := f.turns.Wrap(turnTestRunner(func(_ context.Context, first application.AgentRunRequest) (application.AgentResult, error) {
		other := input
		other.RunID, other.Actor = uuid.New(), f.otherActor
		second := f.turns.Wrap(turnTestRunner(func(_ context.Context, second application.AgentRunRequest) (application.AgentResult, error) {
			if first.SessionToken == second.SessionToken || authenticate(first.SessionToken) != http.StatusOK {
				t.Fatal("concurrent turns did not get independent tokens")
			}
			cancel()
			if authenticate(first.SessionToken) != http.StatusUnauthorized || authenticate(second.SessionToken) != http.StatusOK {
				t.Fatal("cancelling a run did not isolate its token")
			}
			return application.AgentResult{}, nil
		}))
		return second.Run(context.Background(), other)
	}))
	if _, err := run.Run(ctx, input); err != nil {
		t.Fatal(err)
	}
}
