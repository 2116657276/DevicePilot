// Package mcp contains the Go-side, read-only Knowledge MCP adapter.
//
// The adapter deliberately sits above application.KnowledgeTools. It knows
// about JSON-RPC and the frozen knowledge.read.v1 envelope, but it does not
// know about PostgreSQL, MinIO, or model providers.
package mcp

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/catalog"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

const (
	KnowledgeSchemaVersion = "knowledge.read.v1"
	MCPProtocolVersion     = "2025-06-18"
	MCPServerName          = "devicepilot-knowledge"
	maxRequestBytes        = 1 << 20
	maxBatchMessages       = 8
	maxBatchDuration       = 15 * time.Second
	maxResponseBytes       = 768 << 10
)

var supportedProtocolVersions = map[string]struct{}{
	"2025-03-26":       {},
	MCPProtocolVersion: {},
}

// AuthenticateFunc is kept narrow so the adapter cannot bypass the existing
// Go authentication service or invent a second identity store.
type AuthenticateFunc func(context.Context, string) (identity.User, error)

type Options struct {
	Tools                    *application.KnowledgeTools
	Turns                    *TurnRegistry
	Authenticate             AuthenticateFunc
	Now                      func() time.Time
	AllowedOrigins           []string
	ServerVersion            string
	InternalSharedSecret     string
	ActorConcurrencyPerActor int
	MaxConcurrent            int
	CallbackMaxConcurrent    int
}

type Server struct {
	tools                *application.KnowledgeTools
	turns                *TurnRegistry
	authenticate         AuthenticateFunc
	now                  func() time.Time
	allowedOrigins       map[string]struct{}
	serverVersion        string
	internalSharedSecret string
	actorConcurrency     *actorConcurrencyLimiter
	callbackConcurrency  *actorConcurrencyLimiter
	requestSlots         chan struct{}
	callbackSlots        chan struct{}
}

func NewServer(options Options) (*Server, error) {
	if options.Tools == nil || options.Authenticate == nil {
		return nil, fmt.Errorf("%w: incomplete MCP dependencies", domain.ErrValidation)
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	if strings.TrimSpace(options.ServerVersion) == "" {
		options.ServerVersion = KnowledgeSchemaVersion
	}
	if options.MaxConcurrent <= 0 {
		options.MaxConcurrent = 2
	}
	if options.CallbackMaxConcurrent <= 0 {
		options.CallbackMaxConcurrent = 2
	}
	origins := make(map[string]struct{}, len(options.AllowedOrigins))
	for _, origin := range options.AllowedOrigins {
		origin = strings.TrimSpace(origin)
		if origin != "" {
			origins[origin] = struct{}{}
		}
	}
	return &Server{
		tools:                options.Tools,
		turns:                options.Turns,
		authenticate:         options.Authenticate,
		now:                  options.Now,
		allowedOrigins:       origins,
		serverVersion:        options.ServerVersion,
		internalSharedSecret: strings.TrimSpace(options.InternalSharedSecret),
		actorConcurrency:     newActorConcurrencyLimiter(options.ActorConcurrencyPerActor),
		callbackConcurrency:  newActorConcurrencyLimiter(options.ActorConcurrencyPerActor),
		requestSlots:         make(chan struct{}, options.MaxConcurrent),
		callbackSlots:        make(chan struct{}, options.CallbackMaxConcurrent),
	}, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeHTTPError(w, http.StatusMethodNotAllowed, "method_not_allowed", "MCP endpoint only accepts POST")
		return
	}
	if !s.originAllowed(r.Header.Get("Origin")) {
		writeHTTPError(w, http.StatusForbidden, "forbidden", "origin is not allowed")
		return
	}
	if !supportedProtocolHeader(r.Header.Get("MCP-Protocol-Version")) {
		writeHTTPError(w, http.StatusBadRequest, "validation_error", "unsupported MCP protocol version")
		return
	}
	if accept := strings.TrimSpace(r.Header.Get("Accept")); accept != "" && !acceptsMCPResponse(accept) {
		writeHTTPError(w, http.StatusNotAcceptable, "validation_error", "Accept must allow application/json or text/event-stream")
		return
	}
	externalEgress, err := s.externalEgressRequest(r)
	if err != nil {
		writeHTTPError(w, http.StatusForbidden, "forbidden", "external egress authorization is required")
		return
	}
	token, ok := bearerToken(r)
	if !ok {
		writeHTTPError(w, http.StatusUnauthorized, "unauthorized", "valid bearer authentication is required")
		return
	}
	var actor identity.User
	requestContext := r.Context()
	var active turn
	if strings.HasPrefix(token, turnTokenPrefix) {
		active, ok = s.turns.lookup(token)
		if !ok || !externalEgress {
			writeHTTPError(w, http.StatusUnauthorized, "unauthorized", "active MCP turn authorization is required")
			return
		}
		actor = active.request.Actor
		ctx, cancel := context.WithDeadline(requestContext, active.request.Deadline)
		defer cancel()
		stop := context.AfterFunc(active.Context, cancel)
		defer stop()
		requestContext = application.WithKnowledgeEvidencePolicy(ctx, *active.request.Evidence)
		requestContext = context.WithValue(requestContext, turnDeviceKey{}, active.request.Device.ID)
		requestContext = context.WithValue(requestContext, turnRetrievalKey{}, active.retrieval)
	} else {
		actor, err = s.authenticate(requestContext, token)
		if err != nil {
			writeHTTPError(w, http.StatusUnauthorized, "unauthorized", "valid bearer authentication is required")
			return
		}
	}
	// An authorized active turn has its own capacity, including per-actor
	// accounting, so ordinary MCP calls cannot starve a diagnostic callback.
	concurrency, slots := s.actorConcurrency, s.requestSlots
	if active.Context != nil {
		concurrency, slots = s.callbackConcurrency, s.callbackSlots
	}
	if !concurrency.Acquire(actor.ID) {
		w.Header().Set("Retry-After", "1")
		writeHTTPError(w, http.StatusTooManyRequests, "rate_limited", "too many concurrent MCP requests for this actor")
		return
	}
	defer concurrency.Release(actor.ID)
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		w.Header().Set("Retry-After", "1")
		writeHTTPError(w, http.StatusTooManyRequests, "rate_limited", "too many concurrent MCP requests")
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBytes+1))
	if err != nil {
		writeHTTPError(w, http.StatusBadRequest, "validation_error", "invalid request body")
		return
	}
	if len(body) > maxRequestBytes {
		writeHTTPError(w, http.StatusRequestEntityTooLarge, "validation_error", "request body is too large")
		return
	}
	requests, batch, err := decodeMessages(body)
	if err != nil {
		writeRPCError(w, nil, rpcInvalidRequest, "invalid JSON-RPC request")
		return
	}
	dispatchContext := requestContext
	if batch {
		var cancel context.CancelFunc
		dispatchContext, cancel = context.WithTimeout(dispatchContext, maxBatchDuration)
		defer cancel()
	}
	responses := make([]rpcResponse, 0, len(requests))
	for _, message := range requests {
		response, handledNotification := s.dispatch(dispatchContext, actor, message.request, message.notification, externalEgress)
		if !handledNotification {
			responses = append(responses, response)
		}
	}
	if active.Context != nil {
		if _, ok := s.turns.lookup(token); !ok || requestContext.Err() != nil {
			writeHTTPError(w, http.StatusUnauthorized, "unauthorized", "MCP turn has ended")
			return
		}
	}
	if len(responses) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeRPCResponses(w, responses, batch)
}

func (s *Server) externalEgressRequest(r *http.Request) (bool, error) {
	marker := strings.TrimSpace(r.Header.Get("X-DevicePilot-External-Egress"))
	secret := strings.TrimSpace(r.Header.Get("X-Internal-Shared-Secret"))
	if marker == "" && secret == "" {
		return false, nil
	}
	if marker != "approved-sources" || secret == "" || s.internalSharedSecret == "" {
		return false, domain.ErrForbidden
	}
	left, right := []byte(secret), []byte(s.internalSharedSecret)
	if len(left) != len(right) || subtle.ConstantTimeCompare(left, right) != 1 {
		return false, domain.ErrForbidden
	}
	return true, nil
}

func (s *Server) originAllowed(origin string) bool {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return true
	}
	_, ok := s.allowedOrigins[origin]
	return ok
}

func supportedProtocolHeader(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return true
	}
	_, ok := supportedProtocolVersions[value]
	return ok
}

func acceptsMCPResponse(value string) bool {
	for _, part := range strings.Split(value, ",") {
		mediaType := strings.TrimSpace(strings.SplitN(part, ";", 2)[0])
		if mediaType == "application/json" || mediaType == "text/event-stream" || mediaType == "*/*" {
			return true
		}
	}
	return false
}

type turnDeviceKey struct{}

func bearerToken(r *http.Request) (string, bool) {
	parts := strings.SplitN(strings.TrimSpace(r.Header.Get("Authorization")), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return "", false
	}
	token := strings.TrimSpace(parts[1])
	return token, token != ""
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

const (
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
)

type decodedMessage struct {
	request      rpcRequest
	notification bool
}

func decodeMessages(body []byte) ([]decodedMessage, bool, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, false, errors.New("empty JSON-RPC body")
	}
	if trimmed[0] != '[' {
		request, notification, err := decodeRequest(trimmed)
		if err != nil {
			return nil, false, err
		}
		return []decodedMessage{{request: request, notification: notification}}, false, nil
	}
	var values []json.RawMessage
	if err := json.Unmarshal(trimmed, &values); err != nil || len(values) == 0 {
		return nil, true, errors.New("invalid JSON-RPC batch")
	}
	if len(values) > maxBatchMessages {
		return nil, true, errors.New("JSON-RPC batch exceeds message limit")
	}
	result := make([]decodedMessage, 0, len(values))
	for _, value := range values {
		request, notification, err := decodeRequest(value)
		if err != nil {
			return nil, true, err
		}
		result = append(result, decodedMessage{request: request, notification: notification})
	}
	return result, true, nil
}

func decodeRequest(body []byte) (rpcRequest, bool, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	var request rpcRequest
	if err := decoder.Decode(&request); err != nil {
		return rpcRequest{}, false, fmt.Errorf("decode JSON-RPC request: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return rpcRequest{}, false, errors.New("multiple JSON values")
	}
	if request.JSONRPC != "2.0" || strings.TrimSpace(request.Method) == "" {
		return rpcRequest{}, false, errors.New("invalid JSON-RPC envelope")
	}
	return request, len(bytes.TrimSpace(request.ID)) == 0 || bytes.Equal(bytes.TrimSpace(request.ID), []byte("null")), nil
}

func (s *Server) dispatch(parent context.Context, actor identity.User, request rpcRequest, notification, externalEgress bool) (rpcResponse, bool) {
	response := rpcResponse{JSONRPC: "2.0", ID: request.ID}
	if notification {
		if request.Method == "notifications/initialized" || request.Method == "notifications/cancelled" {
			return rpcResponse{}, true
		}
		return rpcResponse{}, true
	}
	switch request.Method {
	case "initialize":
		result, err := s.initialize(request.Params)
		if err != nil {
			response.Error = &rpcError{Code: rpcInvalidParams, Message: "invalid initialize parameters"}
			return response, false
		}
		response.Result = result
	case "ping":
		response.Result = map[string]any{}
	case "tools/list":
		response.Result = map[string]any{"tools": s.toolDefinitions()}
	case "tools/call":
		result, err := s.callTool(parent, actor, request.Params, externalEgress)
		if err != nil {
			response.Error = &rpcError{Code: rpcInvalidParams, Message: "invalid tools/call parameters"}
			return response, false
		}
		response.Result = result
	default:
		response.Error = &rpcError{Code: rpcMethodNotFound, Message: "method not found"}
	}
	return response, false
}

func (s *Server) initialize(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 {
		return nil, errors.New("initialize params are required")
	}
	var params struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if err := decodeJSON(raw, &params, false); err != nil || strings.TrimSpace(params.ProtocolVersion) == "" {
		return nil, errors.New("protocolVersion is required")
	}
	negotiatedVersion := params.ProtocolVersion
	if _, ok := supportedProtocolVersions[params.ProtocolVersion]; !ok {
		// The official TypeScript SDK 1.30 proposes its newest version first.
		// MCP lifecycle negotiation allows a server to answer with a protocol
		// version it supports; subsequent HTTP requests use this returned value.
		if params.ProtocolVersion != "2025-11-25" {
			return nil, errors.New("unsupported protocol version")
		}
		negotiatedVersion = MCPProtocolVersion
	}
	return map[string]any{
		"protocolVersion": negotiatedVersion,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      map[string]any{"name": MCPServerName, "version": s.serverVersion},
	}, nil
}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations"`
}

func (s *Server) toolDefinitions() []mcpTool {
	readonly := map[string]any{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false}
	return []mcpTool{
		{Name: "get_device_context", Description: "读取当前身份可见的设备上下文。", InputSchema: schema([]string{"device_id"}, map[string]any{"device_id": stringSchema(36, 36, "uuid")}), Annotations: readonly},
		{Name: "lookup_fault_code", Description: "读取已审核且适用型号的精确故障码资料。", InputSchema: schema([]string{"brand", "model", "code"}, map[string]any{"brand": stringSchema(1, 120, ""), "model": stringSchema(1, 120, ""), "code": stringSchema(1, 120, ""), "source_id": stringSchema(0, 160, ""), "revision": stringSchema(1, 160, "")}), Annotations: readonly},
		{Name: "search_knowledge", Description: "检索当前身份可见的已审核 active 知识片段。内部质量路径可显式要求直接证据门。", InputSchema: schema([]string{"query", "top_k"}, map[string]any{"query": stringSchema(1, 6000, ""), "brand": stringSchema(0, 120, ""), "model": stringSchema(0, 160, ""), "firmware_family": enumSchema([]string{"marlin", "klipper", "prusa_buddy", "reprap_firmware"}), "document_type": enumSchema([]string{"manual", "configuration", "fault_code", "faq", "safety", "case", "image"}), "fault_code": stringSchema(0, 120, ""), "source_id": stringSchema(0, 160, ""), "revision": stringSchema(0, 160, ""), "chunk_id": stringSchema(36, 36, "uuid"), "top_k": integerSchema(1, 10), "require_direct_evidence": map[string]any{"type": "boolean"}}), Annotations: readonly},
		{Name: "get_document_section", Description: "读取指定 active revision 的章节和可选页码。", InputSchema: schema([]string{"revision_id", "section"}, map[string]any{"revision_id": stringSchema(36, 36, "uuid"), "section": stringSchema(1, 300, ""), "page": integerSchema(1, 100000)}), Annotations: readonly},
		{Name: "search_approved_cases", Description: "只检索已审核的历史案例，不代表当前设备事实。", InputSchema: schema([]string{"symptoms", "top_k"}, map[string]any{"symptoms": stringSchema(1, 6000, ""), "brand": stringSchema(0, 120, ""), "model": stringSchema(0, 160, ""), "fault_code": stringSchema(0, 120, ""), "top_k": integerSchema(1, 10)}), Annotations: readonly},
		{Name: "resolve_device_model", Description: "将品牌和型号解析为规范化支持目录；歧义结果不能直接作为诊断事实。", InputSchema: schema([]string{"brand", "model"}, map[string]any{"brand": stringSchema(1, 120, ""), "model": stringSchema(1, 160, "")}), Annotations: readonly},
		{Name: "list_supported_models", Description: "列出当前可用于检索的设备型号和资料覆盖等级。", InputSchema: schema(nil, map[string]any{"category": stringSchema(0, 80, ""), "brand": stringSchema(0, 120, ""), "family": stringSchema(0, 160, ""), "include_planned": map[string]any{"type": "boolean"}, "limit": integerSchema(1, 100)}), Annotations: readonly},
	}
}

func schema(required []string, properties map[string]any) map[string]any {
	common := map[string]any{
		"schema_version": stringSchema(1, len(KnowledgeSchemaVersion), ""),
		"tool_call_id":   stringSchema(36, 36, "uuid"),
		"actor_id":       stringSchema(36, 36, "uuid"),
		"query_deadline": stringSchema(20, 40, "date-time"),
	}
	for name, value := range common {
		properties[name] = value
	}
	mergedRequired := append([]string{"schema_version", "tool_call_id", "actor_id", "query_deadline"}, required...)
	return map[string]any{"type": "object", "additionalProperties": false, "required": mergedRequired, "properties": properties}
}

func stringSchema(minimum, maximum int, format string) map[string]any {
	value := map[string]any{"type": "string"}
	if minimum > 0 {
		value["minLength"] = minimum
	}
	if maximum > 0 {
		value["maxLength"] = maximum
	}
	if format != "" {
		value["format"] = format
	}
	return value
}

func integerSchema(minimum, maximum int) map[string]any {
	return map[string]any{"type": "integer", "minimum": minimum, "maximum": maximum}
}

func enumSchema(values []string) map[string]any {
	return map[string]any{"type": "string", "enum": values}
}

type toolCallParams struct {
	Name      string                     `json:"name"`
	Arguments map[string]json.RawMessage `json:"arguments"`
}

type commonCall struct {
	SchemaVersion string `json:"schema_version"`
	ToolCallID    string `json:"tool_call_id"`
	ActorID       string `json:"actor_id"`
	QueryDeadline string `json:"query_deadline"`
}

type getDeviceCall struct {
	commonCall
	DeviceID string `json:"device_id"`
}

type lookupFaultCall struct {
	commonCall
	Brand    string `json:"brand"`
	Model    string `json:"model"`
	Code     string `json:"code"`
	SourceID string `json:"source_id"`
	Revision string `json:"revision"`
}

type searchKnowledgeCall struct {
	commonCall
	Query                 string `json:"query"`
	Brand                 string `json:"brand"`
	Model                 string `json:"model"`
	FirmwareFamily        string `json:"firmware_family"`
	DocumentType          string `json:"document_type"`
	FaultCode             string `json:"fault_code"`
	SourceID              string `json:"source_id"`
	Revision              string `json:"revision"`
	ChunkID               string `json:"chunk_id"`
	TopK                  int    `json:"top_k"`
	RequireDirectEvidence bool   `json:"require_direct_evidence"`
}

type sectionCall struct {
	commonCall
	RevisionID string `json:"revision_id"`
	Section    string `json:"section"`
	Page       *int   `json:"page"`
}

type approvedCasesCall struct {
	commonCall
	Symptoms  string `json:"symptoms"`
	Brand     string `json:"brand"`
	Model     string `json:"model"`
	FaultCode string `json:"fault_code"`
	TopK      int    `json:"top_k"`
}

type resolveDeviceModelCall struct {
	commonCall
	Brand string `json:"brand"`
	Model string `json:"model"`
}

type listSupportedModelsCall struct {
	commonCall
	Category       string `json:"category"`
	Brand          string `json:"brand"`
	Family         string `json:"family"`
	IncludePlanned bool   `json:"include_planned"`
	Limit          int    `json:"limit"`
}

func (s *Server) callTool(parent context.Context, actor identity.User, raw json.RawMessage, externalEgress bool) (toolCallResult, error) {
	var params toolCallParams
	if err := decodeJSON(raw, &params, true); err != nil || strings.TrimSpace(params.Name) == "" || params.Arguments == nil {
		return toolCallResult{}, errors.New("invalid tools/call params")
	}
	callID := callIDFromArguments(params.Arguments)
	if _, ok := s.toolByName(params.Name); !ok {
		return s.auditedToolError(parent, actor, params.Name, params.Arguments, callID, "not_found", "tool is not registered"), nil
	}
	if err := rejectUnknownArguments(params.Arguments, params.Name); err != nil {
		return s.auditedToolError(parent, actor, params.Name, params.Arguments, callID, "validation_error", "unknown tool argument"), nil
	}
	deadline, callID, err := parseCommon(params.Arguments)
	if err != nil {
		return s.auditedToolError(parent, actor, params.Name, params.Arguments, callID, "validation_error", "invalid common tool arguments"), nil
	}
	parsedActorID, err := uuid.Parse(strings.TrimSpace(stringValue(params.Arguments["actor_id"])))
	if err != nil || parsedActorID != actor.ID {
		return s.auditedToolError(parent, actor, params.Name, params.Arguments, callID, "unauthorized", "actor identity does not match authentication"), nil
	}
	now := s.now().UTC()
	if !deadline.After(now) {
		return s.auditedToolError(parent, actor, params.Name, params.Arguments, callID, "timeout", "query deadline has expired"), nil
	}
	budget := toolBudget(params.Name)
	effectiveDeadline := deadline
	if maxDeadline := now.Add(budget); effectiveDeadline.After(maxDeadline) {
		effectiveDeadline = maxDeadline
	}
	ctx, cancel := context.WithDeadline(parent, effectiveDeadline)
	defer cancel()
	ctx = application.WithReadAuditCorrelation(ctx, callID)
	var retrieval retrievalSummary
	if params.Name == "search_knowledge" || params.Name == "lookup_fault_code" || params.Name == "search_approved_cases" {
		activeRetrieval, _ := ctx.Value(turnRetrievalKey{}).(*retrievalSummary)
		ctx = application.WithRetrievalObserver(ctx, func(mode knowledge.RetrievalMode, failure knowledge.EmbeddingFailure) {
			retrieval.record(mode, failure)
			if activeRetrieval != nil {
				activeRetrieval.record(mode, failure)
			}
		})
	}

	switch params.Name {
	case "get_device_context":
		var request getDeviceCall
		if err := decodeArguments(params.Arguments, &request); err != nil {
			return s.auditedToolError(ctx, actor, params.Name, params.Arguments, callID, "validation_error", "invalid device context arguments"), nil
		}
		deviceID, err := uuid.Parse(strings.TrimSpace(request.DeviceID))
		if err != nil {
			return s.auditedToolError(ctx, actor, params.Name, params.Arguments, callID, "validation_error", "device_id must be a UUID"), nil
		}
		if bound, ok := ctx.Value(turnDeviceKey{}).(uuid.UUID); ok && bound != deviceID {
			return s.auditedToolError(ctx, actor, params.Name, params.Arguments, callID, "forbidden", "device is outside the MCP turn"), nil
		}
		value, err := s.tools.GetDeviceContext(ctx, actor, deviceID)
		if err != nil {
			return s.errorResult(callID, err, "get_device_context"), nil
		}
		return s.deviceResult(callID, value), nil
	case "lookup_fault_code":
		var request lookupFaultCall
		if err := decodeArguments(params.Arguments, &request); err != nil || strings.TrimSpace(request.Brand) == "" || strings.TrimSpace(request.Model) == "" || strings.TrimSpace(request.Code) == "" {
			return s.auditedToolError(ctx, actor, params.Name, params.Arguments, callID, "validation_error", "brand, model and code are required"), nil
		}
		var hits []knowledge.SearchHit
		var err error
		if externalEgress {
			hits, err = s.tools.LookupFaultCodeExternal(ctx, actor, request.Brand, request.Model, request.Code, request.Revision, 10)
		} else {
			hits, err = s.tools.LookupFaultCode(ctx, actor, request.Brand, request.Model, request.Code, request.Revision, 10)
		}
		if err != nil {
			return s.errorResult(callID, err, "lookup_fault_code"), nil
		}
		hits = filterHitsBySourceID(hits, request.SourceID)
		if len(hits) == 0 {
			return newToolError(callID, "empty_result", "no exact fault-code result"), nil
		}
		return s.searchResult(callID, hits, 16<<10, retrieval.forRole(actor.Role)), nil
	case "search_knowledge":
		var request searchKnowledgeCall
		if err := decodeArguments(params.Arguments, &request); err != nil || strings.TrimSpace(request.Query) == "" || request.TopK < 1 || request.TopK > 10 || !validDocumentType(request.DocumentType) {
			return s.auditedToolError(ctx, actor, params.Name, params.Arguments, callID, "validation_error", "invalid knowledge search arguments"), nil
		}
		var hits []knowledge.SearchHit
		var err error
		if request.ChunkID != "" {
			chunkID, parseErr := uuid.Parse(request.ChunkID)
			if parseErr != nil || chunkID == uuid.Nil || request.SourceID == "" || request.TopK != 1 ||
				request.RequireDirectEvidence || request.DocumentType != "" || request.FaultCode != "" {
				return s.auditedToolError(ctx, actor, params.Name, params.Arguments, callID, "validation_error", "invalid bound knowledge search arguments"), nil
			}
			hits, err = s.tools.SearchBoundKnowledge(ctx, actor, request.Brand, request.Model, request.FirmwareFamily, request.Revision, chunkID, externalEgress)
		} else if request.FirmwareFamily != "" {
			if externalEgress {
				if request.RequireDirectEvidence {
					hits, err = s.tools.SearchKnowledgeWithFirmwareExternalDirect(ctx, actor, request.Query, request.Brand, request.Model, request.FirmwareFamily, request.DocumentType, request.Revision, request.FaultCode, request.TopK)
				} else {
					hits, err = s.tools.SearchKnowledgeWithFirmwareExternal(ctx, actor, request.Query, request.Brand, request.Model, request.FirmwareFamily, request.DocumentType, request.Revision, request.FaultCode, request.TopK)
				}
			} else {
				if request.RequireDirectEvidence {
					hits, err = s.tools.SearchKnowledgeWithFirmwareDirect(ctx, actor, request.Query, request.Brand, request.Model, request.FirmwareFamily, request.DocumentType, request.Revision, request.FaultCode, request.TopK)
				} else {
					hits, err = s.tools.SearchKnowledgeWithFirmware(ctx, actor, request.Query, request.Brand, request.Model, request.FirmwareFamily, request.DocumentType, request.Revision, request.FaultCode, request.TopK)
				}
			}
		} else if externalEgress {
			if request.RequireDirectEvidence {
				hits, err = s.tools.SearchKnowledgeExternalDirect(ctx, actor, request.Query, request.Brand, request.Model, request.DocumentType, request.Revision, request.FaultCode, request.TopK)
			} else {
				hits, err = s.tools.SearchKnowledgeExternal(ctx, actor, request.Query, request.Brand, request.Model, request.DocumentType, request.Revision, request.FaultCode, request.TopK)
			}
		} else {
			if request.RequireDirectEvidence {
				// The direct gate is internal. MCP keeps it usable for local R10
				// evaluation, but callers still need the verified model context.
				hits, err = s.tools.SearchKnowledgeWithFirmwareDirect(ctx, actor, request.Query, request.Brand, request.Model, request.FirmwareFamily, request.DocumentType, request.Revision, request.FaultCode, request.TopK)
			} else {
				hits, err = s.tools.SearchKnowledge(ctx, actor, request.Query, request.Brand, request.Model, request.DocumentType, request.Revision, request.FaultCode, request.TopK)
			}
		}
		if err != nil {
			return s.errorResult(callID, err, "search_knowledge"), nil
		}
		hits = filterHitsBySourceID(hits, request.SourceID)
		if len(hits) == 0 {
			return newToolError(callID, "empty_result", "no reliable knowledge result"), nil
		}
		return s.searchResult(callID, hits, 64<<10, retrieval.forRole(actor.Role)), nil
	case "get_document_section":
		var request sectionCall
		if err := decodeArguments(params.Arguments, &request); err != nil || strings.TrimSpace(request.Section) == "" {
			return s.auditedToolError(ctx, actor, params.Name, params.Arguments, callID, "validation_error", "revision_id and section are required"), nil
		}
		revisionID, err := uuid.Parse(strings.TrimSpace(request.RevisionID))
		if err != nil {
			return s.auditedToolError(ctx, actor, params.Name, params.Arguments, callID, "validation_error", "revision_id must be a UUID"), nil
		}
		var hits []knowledge.SearchHit
		if externalEgress {
			hits, err = s.tools.GetDocumentSectionExternal(ctx, actor, revisionID, request.Section, request.Page, 50)
		} else {
			hits, err = s.tools.GetDocumentSection(ctx, actor, revisionID, request.Section, request.Page, 50)
		}
		if err != nil {
			return s.errorResult(callID, err, "get_document_section"), nil
		}
		if len(hits) == 0 {
			return newToolError(callID, "not_found", "document section is not available"), nil
		}
		return s.searchResult(callID, hits, 32<<10, nil), nil
	case "search_approved_cases":
		var request approvedCasesCall
		if err := decodeArguments(params.Arguments, &request); err != nil || strings.TrimSpace(request.Symptoms) == "" || request.TopK < 1 || request.TopK > 10 {
			return s.auditedToolError(ctx, actor, params.Name, params.Arguments, callID, "validation_error", "symptoms and top_k are required"), nil
		}
		var hits []knowledge.SearchHit
		var err error
		if externalEgress {
			hits, err = s.tools.SearchApprovedCasesExternal(ctx, actor, request.Symptoms, request.Brand, request.Model, request.FaultCode, request.TopK)
		} else {
			hits, err = s.tools.SearchApprovedCases(ctx, actor, request.Symptoms, request.Brand, request.Model, request.FaultCode, request.TopK)
		}
		if err != nil {
			return s.errorResult(callID, err, "search_approved_cases"), nil
		}
		if len(hits) == 0 {
			return newToolError(callID, "empty_result", "no approved case result"), nil
		}
		return s.searchResult(callID, hits, 64<<10, retrieval.forRole(actor.Role)), nil
	case "resolve_device_model":
		var request resolveDeviceModelCall
		if err := decodeArguments(params.Arguments, &request); err != nil || strings.TrimSpace(request.Brand) == "" || strings.TrimSpace(request.Model) == "" {
			return s.auditedToolError(ctx, actor, params.Name, params.Arguments, callID, "validation_error", "brand and model are required"), nil
		}
		value, err := s.tools.ResolveDeviceModel(ctx, actor, request.Brand, request.Model)
		if err != nil {
			return s.errorResult(callID, err, "resolve_device_model"), nil
		}
		return s.modelResolutionResult(callID, value), nil
	case "list_supported_models":
		var request listSupportedModelsCall
		if err := decodeArguments(params.Arguments, &request); err != nil || request.Limit < 0 || request.Limit > 100 {
			return s.auditedToolError(ctx, actor, params.Name, params.Arguments, callID, "validation_error", "invalid model list arguments"), nil
		}
		values, err := s.tools.ListSupportedModels(ctx, actor, application.ProductModelListQuery{Category: request.Category, Brand: request.Brand, Family: request.Family, IncludePlanned: request.IncludePlanned, Limit: request.Limit})
		if err != nil {
			return s.errorResult(callID, err, "list_supported_models"), nil
		}
		if len(values) == 0 {
			return newToolError(callID, "empty_result", "no supported model result"), nil
		}
		return s.modelListResult(callID, values), nil
	default:
		return s.auditedToolError(ctx, actor, params.Name, params.Arguments, callID, "not_found", "tool is not registered"), nil
	}
}

func (s *Server) auditedToolError(ctx context.Context, actor identity.User, toolName string, parameters any, callID, code, message string) toolCallResult {
	if callID != "" {
		ctx = application.WithReadAuditCorrelation(ctx, callID)
	}
	if err := s.tools.AuditReadCall(ctx, actor, toolName, parameters, "error:"+code, code); err != nil {
		return newToolError(callID, "dependency_unavailable", "read audit is unavailable")
	}
	return newToolError(callID, code, message)
}

func toolBudget(name string) time.Duration {
	switch name {
	case "get_device_context":
		return time.Second
	case "lookup_fault_code", "get_document_section":
		return 2 * time.Second
	case "resolve_device_model":
		return time.Second
	case "list_supported_models":
		return 2 * time.Second
	case "search_knowledge":
		// The strict external path first runs the local embedding query and
		// direct-evidence gate across several knowledge layers. Keep enough
		// room for that local work inside the Agent's 30-second total budget.
		return 12 * time.Second
	default:
		return 8 * time.Second
	}
}

func validDocumentType(value string) bool {
	if value == "" {
		return true
	}
	switch value {
	case "manual", "configuration", "fault_code", "faq", "safety", "case", "image":
		return true
	default:
		return false
	}
}

func (s *Server) toolByName(name string) (mcpTool, bool) {
	for _, tool := range s.toolDefinitions() {
		if tool.Name == name {
			return tool, true
		}
	}
	return mcpTool{}, false
}

func parseCommon(arguments map[string]json.RawMessage) (time.Time, string, error) {
	var request commonCall
	data, err := json.Marshal(arguments)
	if err != nil {
		return time.Time{}, callIDFromArguments(arguments), err
	}
	if err := decodeJSON(data, &request, false); err != nil {
		return time.Time{}, callIDFromArguments(arguments), err
	}
	callID, err := uuid.Parse(strings.TrimSpace(request.ToolCallID))
	if err != nil || request.SchemaVersion != KnowledgeSchemaVersion {
		return time.Time{}, callID.String(), errors.New("invalid schema or tool call id")
	}
	deadline, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(request.QueryDeadline))
	if err != nil {
		return time.Time{}, callID.String(), errors.New("invalid query deadline")
	}
	return deadline.UTC(), callID.String(), nil
}

func callIDFromArguments(arguments map[string]json.RawMessage) string {
	value := stringValue(arguments["tool_call_id"])
	parsed, err := uuid.Parse(strings.TrimSpace(value))
	if err != nil {
		return ""
	}
	return parsed.String()
}

func stringValue(raw json.RawMessage) string {
	var value string
	if len(raw) == 0 || json.Unmarshal(raw, &value) != nil {
		return ""
	}
	return value
}

func decodeArguments(arguments map[string]json.RawMessage, target any) error {
	data, err := json.Marshal(arguments)
	if err != nil {
		return err
	}
	return decodeJSON(data, target, true)
}

func decodeJSON(data []byte, target any, rejectUnknown bool) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	if rejectUnknown {
		decoder.DisallowUnknownFields()
	}
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("multiple JSON values")
	}
	return nil
}

func rejectUnknownArguments(arguments map[string]json.RawMessage, toolName string) error {
	allowed := map[string]struct{}{
		"schema_version": {}, "tool_call_id": {}, "actor_id": {}, "query_deadline": {},
	}
	switch toolName {
	case "get_device_context":
		allowed["device_id"] = struct{}{}
	case "lookup_fault_code":
		allowed["brand"], allowed["model"], allowed["code"], allowed["source_id"], allowed["revision"] = struct{}{}, struct{}{}, struct{}{}, struct{}{}, struct{}{}
	case "search_knowledge":
		allowed["query"], allowed["brand"], allowed["model"], allowed["firmware_family"], allowed["document_type"], allowed["fault_code"], allowed["source_id"], allowed["revision"], allowed["top_k"], allowed["require_direct_evidence"] = struct{}{}, struct{}{}, struct{}{}, struct{}{}, struct{}{}, struct{}{}, struct{}{}, struct{}{}, struct{}{}, struct{}{}
		allowed["chunk_id"] = struct{}{}
	case "get_document_section":
		allowed["revision_id"], allowed["section"], allowed["page"] = struct{}{}, struct{}{}, struct{}{}
	case "search_approved_cases":
		allowed["symptoms"], allowed["brand"], allowed["model"], allowed["fault_code"], allowed["top_k"] = struct{}{}, struct{}{}, struct{}{}, struct{}{}, struct{}{}
	case "resolve_device_model":
		allowed["brand"], allowed["model"] = struct{}{}, struct{}{}
	case "list_supported_models":
		allowed["category"], allowed["brand"], allowed["family"], allowed["include_planned"], allowed["limit"] = struct{}{}, struct{}{}, struct{}{}, struct{}{}, struct{}{}
	}
	for name, value := range arguments {
		if _, ok := allowed[name]; !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return errors.New("unknown or null argument")
		}
	}
	return nil
}

type toolCallResult struct {
	Content           []contentBlock `json:"content"`
	StructuredContent any            `json:"structuredContent,omitempty"`
	IsError           bool           `json:"isError,omitempty"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type readEnvelope struct {
	SchemaVersion string               `json:"schema_version"`
	ToolCallID    string               `json:"tool_call_id"`
	RetrievedAt   time.Time            `json:"retrieved_at"`
	Items         []any                `json:"items"`
	Citations     []citation           `json:"citations"`
	AccessFilter  string               `json:"access_filter"`
	Truncated     bool                 `json:"truncated"`
	Retrieval     *knowledge.Retrieval `json:"retrieval,omitempty"`
}

type errorEnvelope struct {
	SchemaVersion string    `json:"schema_version"`
	ToolCallID    string    `json:"tool_call_id"`
	Error         toolError `json:"error"`
}

type toolError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type citation struct {
	SourceID                   string   `json:"source_id"`
	DocumentID                 string   `json:"document_id"`
	RevisionID                 string   `json:"revision_id"`
	ChunkID                    string   `json:"chunk_id"`
	ChunkIndex                 int      `json:"chunk_index"`
	Revision                   string   `json:"revision"`
	Title                      string   `json:"title"`
	Section                    string   `json:"section"`
	Page                       int      `json:"page,omitempty"`
	ContentHash                string   `json:"content_hash"`
	SourceURL                  string   `json:"source_url"`
	License                    string   `json:"license"`
	ApplicableModels           []string `json:"applicable_models,omitempty"`
	ApplicableFirmwareFamilies []string `json:"applicable_firmware_families,omitempty"`
	ApplicableFirmwareVersions []string `json:"applicable_firmware_versions,omitempty"`
	KnowledgeLayer             string   `json:"knowledge_layer,omitempty"`
	ExternalProcessingApproved bool     `json:"external_processing_approved"`
}

type searchItem struct {
	ChunkID                    string   `json:"chunk_id"`
	ChunkIndex                 int      `json:"chunk_index"`
	DocumentID                 string   `json:"document_id"`
	RevisionID                 string   `json:"revision_id"`
	SourceID                   string   `json:"source_id"`
	Title                      string   `json:"title"`
	Section                    string   `json:"section"`
	Page                       int      `json:"page,omitempty"`
	Excerpt                    string   `json:"excerpt"`
	ContentHash                string   `json:"content_hash"`
	SourceURL                  string   `json:"source_url"`
	Revision                   string   `json:"revision"`
	License                    string   `json:"license"`
	DocumentType               string   `json:"document_type"`
	Language                   string   `json:"language"`
	ApplicableBrands           []string `json:"applicable_brands,omitempty"`
	ApplicableModels           []string `json:"applicable_models,omitempty"`
	ApplicableFirmwareFamilies []string `json:"applicable_firmware_families,omitempty"`
	ApplicableFirmwareVersions []string `json:"applicable_firmware_versions,omitempty"`
	ParserVersion              string   `json:"parser_version"`
	EmbeddingModel             string   `json:"embedding_model,omitempty"`
	EmbeddingModelVersion      string   `json:"embedding_model_version,omitempty"`
	KnowledgeLayer             string   `json:"knowledge_layer"`
	Score                      float64  `json:"score"`
}

type modelItem struct {
	ID             string   `json:"id"`
	Category       string   `json:"category"`
	Brand          string   `json:"brand"`
	Family         string   `json:"family"`
	Model          string   `json:"model"`
	Aliases        []string `json:"aliases,omitempty"`
	FirmwareFamily string   `json:"firmware_family,omitempty"`
	CoverageLevel  string   `json:"coverage_level"`
	Status         string   `json:"status"`
}

type modelResolutionItem struct {
	Brand      string      `json:"brand"`
	Model      string      `json:"model"`
	Status     string      `json:"status"`
	Candidates []modelItem `json:"candidates"`
}

func (s *Server) deviceResult(callID string, value application.DeviceContext) toolCallResult {
	envelope := readEnvelope{SchemaVersion: KnowledgeSchemaVersion, ToolCallID: callID, RetrievedAt: s.now().UTC(), Items: []any{value}, Citations: []citation{}, AccessFilter: "owner_and_visibility"}
	return s.envelopeResult(envelope, 8<<10)
}

func (s *Server) searchResult(callID string, hits []knowledge.SearchHit, maxBytes int, retrieval *knowledge.Retrieval) toolCallResult {
	envelope := readEnvelope{SchemaVersion: KnowledgeSchemaVersion, ToolCallID: callID, RetrievedAt: s.now().UTC(), AccessFilter: "owner_and_visibility", Retrieval: retrieval}
	seen := make(map[uuid.UUID]struct{}, len(hits))
	for _, hit := range hits {
		if _, ok := seen[hit.ChunkID]; ok {
			continue
		}
		seen[hit.ChunkID] = struct{}{}
		envelope.Items = append(envelope.Items, searchItemFromHit(hit))
		envelope.Citations = append(envelope.Citations, citationFromHit(hit))
	}
	return s.envelopeResult(envelope, maxBytes)
}

func filterHitsBySourceID(hits []knowledge.SearchHit, sourceID string) []knowledge.SearchHit {
	sourceID = strings.TrimSpace(sourceID)
	if sourceID == "" {
		return hits
	}
	filtered := make([]knowledge.SearchHit, 0, len(hits))
	for _, hit := range hits {
		if hit.SourceID == sourceID {
			filtered = append(filtered, hit)
		}
	}
	return filtered
}

func searchItemFromHit(hit knowledge.SearchHit) searchItem {
	return searchItem{ChunkID: hit.ChunkID.String(), ChunkIndex: hit.ChunkIndex, DocumentID: hit.DocumentID.String(), RevisionID: hit.RevisionID.String(), SourceID: hit.SourceID, Title: hit.Title, Section: hit.Section, Page: hit.Page, Excerpt: hit.Excerpt, ContentHash: hit.ContentHash, SourceURL: hit.SourceURL, Revision: hit.SourceRevision, License: hit.License, DocumentType: hit.DocumentType, Language: hit.Language, ApplicableBrands: append([]string(nil), hit.ApplicableBrands...), ApplicableModels: append([]string(nil), hit.ApplicableModels...), ApplicableFirmwareFamilies: append([]string(nil), hit.ApplicableFirmwareFamilies...), ApplicableFirmwareVersions: append([]string(nil), hit.ApplicableFirmwareVersions...), ParserVersion: hit.ParserVersion, EmbeddingModel: hit.EmbeddingModel, EmbeddingModelVersion: hit.EmbeddingModelVersion, KnowledgeLayer: string(hit.KnowledgeLayer), Score: hit.Score}
}

func modelItemFromProductModel(value catalog.ProductModel) modelItem {
	return modelItem{ID: value.ID.String(), Category: value.Category, Brand: value.Brand, Family: value.Family, Model: value.Model, Aliases: append([]string(nil), value.Aliases...), FirmwareFamily: value.FirmwareFamily, CoverageLevel: string(value.CoverageLevel), Status: string(value.Status)}
}

func (s *Server) modelResolutionResult(callID string, value application.ModelResolution) toolCallResult {
	items := make([]modelItem, 0, len(value.Candidates))
	for _, candidate := range value.Candidates {
		items = append(items, modelItemFromProductModel(candidate))
	}
	envelope := readEnvelope{SchemaVersion: KnowledgeSchemaVersion, ToolCallID: callID, RetrievedAt: s.now().UTC(), Items: []any{modelResolutionItem{Brand: value.Brand, Model: value.Model, Status: value.Status, Candidates: items}}, Citations: []citation{}, AccessFilter: "owner_and_visibility"}
	return s.envelopeResult(envelope, 16<<10)
}

func (s *Server) modelListResult(callID string, values []catalog.ProductModel) toolCallResult {
	envelope := readEnvelope{SchemaVersion: KnowledgeSchemaVersion, ToolCallID: callID, RetrievedAt: s.now().UTC(), Citations: []citation{}, AccessFilter: "owner_and_visibility"}
	for _, value := range values {
		envelope.Items = append(envelope.Items, modelItemFromProductModel(value))
	}
	return s.envelopeResult(envelope, 32<<10)
}

func citationFromHit(hit knowledge.SearchHit) citation {
	return citation{SourceID: hit.SourceID, DocumentID: hit.DocumentID.String(), RevisionID: hit.RevisionID.String(), ChunkID: hit.ChunkID.String(), ChunkIndex: hit.ChunkIndex, Revision: hit.SourceRevision, Title: hit.Title, Section: hit.Section, Page: hit.Page, ContentHash: hit.ContentHash, SourceURL: hit.SourceURL, License: hit.License, ApplicableModels: append([]string(nil), hit.ApplicableModels...), ApplicableFirmwareFamilies: append([]string(nil), hit.ApplicableFirmwareFamilies...), ApplicableFirmwareVersions: append([]string(nil), hit.ApplicableFirmwareVersions...), KnowledgeLayer: string(hit.KnowledgeLayer), ExternalProcessingApproved: hit.AllowExternalProcessing || hit.ExternalEgressApproved}
}

func (s *Server) envelopeResult(envelope readEnvelope, maxBytes int) toolCallResult {
	for {
		structured, _ := json.Marshal(envelope)
		result := toolCallResult{Content: []contentBlock{{Type: "text", Text: fmt.Sprintf("%s: %d item(s), truncated=%t", envelope.SchemaVersion, len(envelope.Items), envelope.Truncated)}}, StructuredContent: envelope}
		encoded, _ := json.Marshal(result)
		if len(structured) <= maxBytes && len(encoded) <= maxBytes {
			return result
		}
		if len(envelope.Items) > 0 {
			envelope.Items = envelope.Items[:len(envelope.Items)-1]
			if len(envelope.Citations) > len(envelope.Items) {
				envelope.Citations = envelope.Citations[:len(envelope.Items)]
			}
			envelope.Truncated = true
			continue
		}
		envelope.Citations = nil
		envelope.Truncated = true
		return toolCallResult{Content: []contentBlock{{Type: "text", Text: envelope.SchemaVersion + ": result truncated"}}, StructuredContent: envelope}
	}
}

func (s *Server) errorResult(callID string, err error, toolName string) toolCallResult {
	code := errorClass(err)
	if code == "not_found" && toolName == "lookup_fault_code" {
		code = "empty_result"
	}
	return newToolError(callID, code, errorMessage(code))
}

func newToolError(callID, code, message string) toolCallResult {
	envelope := errorEnvelope{SchemaVersion: KnowledgeSchemaVersion, ToolCallID: callID, Error: toolError{Code: code, Message: message}}
	return toolCallResult{Content: []contentBlock{{Type: "text", Text: code + ": " + message}}, StructuredContent: envelope, IsError: true}
}

func errorClass(err error) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "timeout"
	}
	switch {
	case errors.Is(err, domain.ErrValidation):
		return "validation_error"
	case errors.Is(err, domain.ErrUnauthorized):
		return "unauthorized"
	case errors.Is(err, domain.ErrForbidden):
		return "forbidden"
	case errors.Is(err, domain.ErrNotFound):
		return "not_found"
	case errors.Is(err, domain.ErrDependency):
		return "dependency_unavailable"
	case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrIdempotencyConflict):
		return "revision_conflict"
	default:
		return "dependency_unavailable"
	}
}

func errorMessage(code string) string {
	switch code {
	case "validation_error":
		return "tool arguments are invalid"
	case "unauthorized":
		return "authentication is required"
	case "forbidden":
		return "the current identity cannot access this data"
	case "not_found":
		return "the requested knowledge is not available"
	case "empty_result":
		return "no reliable result was found"
	case "timeout":
		return "the read operation exceeded its deadline"
	case "revision_conflict":
		return "the requested revision is not usable"
	default:
		return "the knowledge dependency is unavailable"
	}
}

func writeRPCResponse(w http.ResponseWriter, response rpcResponse) {
	writeRPCResponses(w, []rpcResponse{response}, false)
}

func writeRPCResponses(w http.ResponseWriter, responses []rpcResponse, batch bool) {
	var value any
	if batch {
		value = responses
	} else if len(responses) > 0 {
		value = responses[0]
	} else {
		writeHTTPError(w, http.StatusInternalServerError, "internal_error", "MCP response is empty")
		return
	}
	payload, err := json.Marshal(value)
	if err != nil {
		writeHTTPError(w, http.StatusInternalServerError, "internal_error", "MCP response could not be encoded")
		return
	}
	if len(payload) > maxResponseBytes {
		writeHTTPError(w, http.StatusRequestEntityTooLarge, "response_too_large", "MCP response exceeds the size limit")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(payload, '\n'))
}

func writeRPCError(w http.ResponseWriter, id json.RawMessage, code int, message string) {
	writeRPCResponse(w, rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: message}})
}

func writeHTTPError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": code, "message": message})
}
