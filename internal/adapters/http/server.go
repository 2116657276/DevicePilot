package httpadapter

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/workorder"
)

type Server struct {
	app                   *application.Service
	knowledge             *application.KnowledgeService
	quality               *application.QualityReportService
	logger                *slog.Logger
	metrics               *serverMetrics
	loginLimiter          *loginRateLimiter
	registrationLimiter   *loginRateLimiter
	diagnosticLimiter     *loginRateLimiter
	diagnosticConcurrency *actorConcurrencyLimiter
}

type ServerOptions struct {
	LoginRateLimitPerMinute        int
	RegistrationRateLimitPerMinute int
	DiagnosticRateLimitPerMinute   int
	DiagnosticConcurrencyPerActor  int
	QualityReports                 *application.QualityReportService
}

const (
	workOrderRealtimePollInterval = 250 * time.Millisecond
	workOrderRealtimeHeartbeat    = 10 * time.Second
	workOrderRealtimeMaxDuration  = 30 * time.Second
)

type contextKey string

const (
	traceIDKey contextKey = "trace_id"
	actorKey   contextKey = "actor"
)

func NewServer(app *application.Service, logger *slog.Logger, internalHandlers ...http.Handler) (http.Handler, error) {
	return NewServerWithOptions(app, nil, logger, ServerOptions{}, internalHandlers...)
}

func NewServerWithKnowledge(app *application.Service, knowledge *application.KnowledgeService, logger *slog.Logger, internalHandlers ...http.Handler) (http.Handler, error) {
	return NewServerWithOptions(app, knowledge, logger, ServerOptions{}, internalHandlers...)
}

func NewServerWithOptions(app *application.Service, knowledge *application.KnowledgeService, logger *slog.Logger, options ServerOptions, internalHandlers ...http.Handler) (http.Handler, error) {
	if app == nil {
		return nil, fmt.Errorf("%w: application service is nil", domain.ErrValidation)
	}
	if len(internalHandlers) > 1 {
		return nil, fmt.Errorf("%w: only one internal handler is supported", domain.ErrValidation)
	}
	if logger == nil {
		logger = slog.Default()
	}
	server := &Server{app: app, knowledge: knowledge, quality: options.QualityReports, logger: logger, metrics: newServerMetrics(), loginLimiter: newLoginRateLimiter(options.LoginRateLimitPerMinute), registrationLimiter: newRateLimiter(options.RegistrationRateLimitPerMinute, 5), diagnosticLimiter: newRateLimiter(options.DiagnosticRateLimitPerMinute, 10), diagnosticConcurrency: newActorConcurrencyLimiter(options.DiagnosticConcurrencyPerActor)}
	router := chi.NewRouter()
	router.Use(server.recoverMiddleware, server.requestMiddleware, server.metricsMiddleware)
	generatedHandler := HandlerWithOptions(&contractServer{server: server}, ChiServerOptions{BaseRouter: router, ErrorHandlerFunc: generatedParameterError})
	if len(internalHandlers) == 1 && internalHandlers[0] != nil {
		router.Handle("/internal/mcp", internalHandlers[0])
	}
	protectedHandler := server.authMiddleware(generatedHandler)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requiresAuthentication(r) {
			protectedHandler.ServeHTTP(w, r)
			return
		}
		generatedHandler.ServeHTTP(w, r)
	})
	return server.securityHeadersMiddleware(handler), nil
}

func generatedParameterError(w http.ResponseWriter, r *http.Request, _ error) {
	writeProblem(w, r, http.StatusUnprocessableEntity, "validation_error", "请求参数不合法")
}

// securityHeadersMiddleware applies response headers that are safe for both
// JSON API responses and the internal MCP endpoint. The API does not serve
// browser HTML, so the CSP intentionally has no script/style/source grants.
// HSTS is deliberately omitted because local development uses plain HTTP.
func (s *Server) securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("X-Frame-Options", "DENY")
		header.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		header.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		next.ServeHTTP(w, r)
	})
}

// contractServer is the only bridge from the generated OpenAPI server
// interface to the application-facing handlers. The generated wrapper owns
// path/header binding; the lower-case methods keep business request decoding
// and error mapping in this adapter.
type contractServer struct {
	server *Server
}

func (s *contractServer) GetHealth(w http.ResponseWriter, r *http.Request)    { s.server.health(w, r) }
func (s *contractServer) GetReadiness(w http.ResponseWriter, r *http.Request) { s.server.ready(w, r) }
func (s *contractServer) Login(w http.ResponseWriter, r *http.Request)        { s.server.login(w, r) }
func (s *contractServer) Logout(w http.ResponseWriter, r *http.Request)       { s.server.logout(w, r) }
func (s *contractServer) Register(w http.ResponseWriter, r *http.Request)     { s.server.register(w, r) }
func (s *contractServer) GetMetrics(w http.ResponseWriter, r *http.Request) {
	s.server.metrics.Handler().ServeHTTP(w, r)
}
func (s *contractServer) ListDevices(w http.ResponseWriter, r *http.Request, params ListDevicesParams) {
	s.server.listDevices(w, r, params)
}
func (s *contractServer) CreateDevice(w http.ResponseWriter, r *http.Request) {
	s.server.createDevice(w, r)
}
func (s *contractServer) CreateDiagnosticSession(w http.ResponseWriter, r *http.Request) {
	s.server.createDiagnosticSession(w, r)
}
func (s *contractServer) SendDiagnosticMessage(w http.ResponseWriter, r *http.Request, _ SessionId, _ SendDiagnosticMessageParams) {
	s.server.sendDiagnosticMessage(w, r)
}
func (s *contractServer) GetDiagnosticSessionHistory(w http.ResponseWriter, r *http.Request, sessionID SessionId, params GetDiagnosticSessionHistoryParams) {
	s.server.getDiagnosticSessionHistory(w, r, sessionID, params)
}
func (s *contractServer) StreamDiagnosis(w http.ResponseWriter, r *http.Request, params StreamDiagnosisParams) {
	s.server.streamDiagnosis(w, r, params)
}
func (s *contractServer) ConnectWorkOrderRealtime(w http.ResponseWriter, r *http.Request, params ConnectWorkOrderRealtimeParams) {
	s.server.workOrderRealtime(w, r, params)
}
func (s *contractServer) ListWorkOrders(w http.ResponseWriter, r *http.Request, params ListWorkOrdersParams) {
	s.server.listWorkOrders(w, r, params)
}
func (s *contractServer) ListWorkOrderCollaborators(w http.ResponseWriter, r *http.Request) {
	s.server.listWorkOrderCollaborators(w, r)
}
func (s *contractServer) AssignWorkOrderTechnician(w http.ResponseWriter, r *http.Request, _ openapi_types.UUID, _ AssignWorkOrderTechnicianParams) {
	s.server.assignWorkOrderTechnician(w, r)
}
func (s *contractServer) ListWorkOrderComments(w http.ResponseWriter, r *http.Request, _ openapi_types.UUID) {
	s.server.listWorkOrderComments(w, r)
}
func (s *contractServer) CreateWorkOrderComment(w http.ResponseWriter, r *http.Request, _ openapi_types.UUID, _ CreateWorkOrderCommentParams) {
	s.server.createWorkOrderComment(w, r)
}
func (s *contractServer) ConfirmWorkOrderDraft(w http.ResponseWriter, r *http.Request, _ openapi_types.UUID, _ ConfirmWorkOrderDraftParams) {
	s.server.confirmWorkOrder(w, r)
}
func (s *contractServer) ListWorkOrderEvents(w http.ResponseWriter, r *http.Request, workOrderID openapi_types.UUID, params ListWorkOrderEventsParams) {
	s.server.listWorkOrderEvents(w, r, uuid.UUID(workOrderID), params)
}
func (s *contractServer) TransitionWorkOrder(w http.ResponseWriter, r *http.Request, _ openapi_types.UUID, _ TransitionWorkOrderParams) {
	s.server.transitionWorkOrder(w, r)
}
func (s *contractServer) GetWorkOrderRepairResult(w http.ResponseWriter, r *http.Request, _ openapi_types.UUID) {
	s.server.getWorkOrderRepairResult(w, r)
}
func (s *contractServer) SaveWorkOrderRepairResult(w http.ResponseWriter, r *http.Request, _ openapi_types.UUID, _ SaveWorkOrderRepairResultParams) {
	s.server.saveWorkOrderRepairResult(w, r)
}
func (s *contractServer) GetKnowledgeRevision(w http.ResponseWriter, r *http.Request, revisionID RevisionId) {
	s.server.getKnowledgeRevision(w, r, revisionID)
}
func (s *contractServer) RetryKnowledgeRevision(w http.ResponseWriter, r *http.Request, revisionID RevisionId, params RetryKnowledgeRevisionParams) {
	s.server.retryKnowledgeRevision(w, r, revisionID, params)
}
func (s *contractServer) RevokeKnowledgeRevision(w http.ResponseWriter, r *http.Request, revisionID RevisionId, params RevokeKnowledgeRevisionParams) {
	s.server.revokeKnowledgeRevision(w, r, revisionID, params)
}
func (s *contractServer) ListKnowledgeSources(w http.ResponseWriter, r *http.Request, params ListKnowledgeSourcesParams) {
	s.server.listKnowledgeSources(w, r, params)
}
func (s *contractServer) CreateKnowledgeSource(w http.ResponseWriter, r *http.Request, params CreateKnowledgeSourceParams) {
	s.server.createKnowledgeSource(w, r, params)
}
func (s *contractServer) GetKnowledgeSource(w http.ResponseWriter, r *http.Request, sourceID SourceId) {
	s.server.getKnowledgeSource(w, r, sourceID)
}
func (s *contractServer) GetQualityOverview(w http.ResponseWriter, r *http.Request) {
	s.server.getQualityOverview(w, r)
}

var _ ServerInterface = (*contractServer)(nil)

func requiresAuthentication(r *http.Request) bool {
	path := r.URL.Path
	if path == "/v1/auth/login" || path == "/v1/auth/register" {
		return false
	}
	// Default-protect every versioned endpoint. New sensitive routes cannot be
	// accidentally exposed merely because this allowlist was not updated.
	return strings.HasPrefix(path, "/v1/")
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "service": "devicecopilot-api"})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	checks := s.app.Readiness(r.Context())
	status := "ready"
	code := http.StatusOK
	for _, value := range checks {
		if value == "failed" {
			status = "not_ready"
			code = http.StatusServiceUnavailable
			break
		}
	}
	writeJSON(w, code, map[string]any{"status": status, "checks": checks})
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	var request registerRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	if allowed, retryAfter := s.registrationLimiter.Allow(loginClientKey(r)); !allowed {
		writeRateLimited(w, r, retryAfter, "注册请求过于频繁，请稍后重试")
		return
	}
	user, err := s.app.Register(r.Context(), application.RegisterCommand{Email: request.Email, Password: request.Password, DisplayName: request.DisplayName})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, userResponseFromDomain(user))
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var request loginRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	if allowed, retryAfter := s.loginLimiter.Allow(loginClientKey(r)); !allowed {
		s.metrics.recordLogin("rate_limited")
		writeRateLimited(w, r, retryAfter, "登录请求过于频繁，请稍后重试")
		return
	}
	result, err := s.app.Login(r.Context(), application.LoginCommand{Email: request.Email, Password: request.Password})
	if err != nil {
		if errors.Is(err, domain.ErrUnauthorized) {
			s.metrics.recordLogin("unauthorized")
		} else {
			s.metrics.recordLogin("error")
		}
		writeAppError(w, r, err)
		return
	}
	s.metrics.recordLogin("success")
	writeJSON(w, http.StatusOK, loginResponse{User: userResponseFromDomain(result.User), SessionToken: result.SessionToken, SessionExpiresAt: result.SessionExpiresAt})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	token := bearerToken(r)
	if err := s.app.Logout(r.Context(), actorFromContext(r.Context()), token); err != nil {
		writeAppError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request, params ListDevicesParams) {
	actor := actorFromContext(r.Context())
	cursor, err := decodePageCursor(pointerString(params.Cursor), "devices")
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	var after *application.DeviceCursor
	if cursor != nil {
		after = &application.DeviceCursor{CreatedAt: cursor.CreatedAt, ID: cursor.ID}
	}
	limit := int64(0)
	if params.PageSize != nil {
		limit = int64(*params.PageSize)
	}
	page, err := s.app.ListDevicesPage(r.Context(), actor, application.DeviceListQuery{After: after, Limit: limit})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := deviceListResponse{Items: make([]deviceResponse, 0, len(page.Items))}
	for _, value := range page.Items {
		response.Items = append(response.Items, deviceResponseFromDomain(value))
	}
	if page.NextCursor != nil {
		response.NextCursor = encodePageCursor("devices", page.NextCursor.CreatedAt, page.NextCursor.ID)
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) createDevice(w http.ResponseWriter, r *http.Request) {
	var request createDeviceRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	actor := actorFromContext(r.Context())
	value, err := s.app.CreateDevice(r.Context(), application.CreateDeviceCommand{Actor: actor, Brand: request.Brand, Model: request.Model, SerialNumber: request.SerialNumber, PurchaseDate: request.PurchaseDate, Notes: request.Notes})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, deviceResponseFromDomain(value))
}

func (s *Server) createDiagnosticSession(w http.ResponseWriter, r *http.Request) {
	var request createDiagnosticSessionRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	deviceID, err := uuid.Parse(request.DeviceID)
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	value, err := s.app.CreateDiagnosticSession(r.Context(), application.CreateDiagnosticSessionCommand{Actor: actorFromContext(r.Context()), DeviceID: deviceID, InitialQuestion: request.InitialQuestion})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, diagnosticSessionResponseFromDomain(value))
}

func (s *Server) getDiagnosticSessionHistory(w http.ResponseWriter, r *http.Request, sessionID SessionId, params GetDiagnosticSessionHistoryParams) {
	after := int64(0)
	if params.AfterSequence != nil {
		after = *params.AfterSequence
	}
	history, err := s.app.GetDiagnosticSessionHistory(r.Context(), actorFromContext(r.Context()), uuid.UUID(sessionID), after, 100)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := diagnosticSessionHistoryResponse{Session: diagnosticSessionResponseFromDomain(history.Session), Messages: make([]diagnosticMessageResponse, 0, len(history.Messages)), NextCursor: history.NextCursor}
	if history.CurrentDraft != nil {
		response.CurrentDraft = workOrderDraftResponseFromDomain(*history.CurrentDraft)
	}
	for _, message := range history.Messages {
		response.Messages = append(response.Messages, diagnosticMessageResponseFromApplication(message))
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) sendDiagnosticMessage(w http.ResponseWriter, r *http.Request) {
	var request diagnosticMessageRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	if len(request.AttachmentIDs) > 0 {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	sessionID, err := uuid.Parse(chi.URLParam(r, "sessionId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	actor := actorFromContext(r.Context())
	if allowed, retryAfter := s.diagnosticLimiter.Allow(actor.ID.String()); !allowed {
		writeRateLimited(w, r, retryAfter, "诊断请求过于频繁，请稍后重试")
		return
	}
	if !s.diagnosticConcurrency.Acquire(actor.ID) {
		writeRateLimited(w, r, time.Second, "当前账号的诊断任务正在处理中，请稍后重试")
		return
	}
	defer s.diagnosticConcurrency.Release(actor.ID)
	value, err := s.app.SendDiagnosticMessage(r.Context(), application.SendDiagnosticMessageCommand{Actor: actor, SessionID: sessionID, Content: request.Content, IdempotencyKey: r.Header.Get("Idempotency-Key"), SessionToken: bearerToken(r)})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, diagnosticResultResponseFromDomain(value))
}

func (s *Server) listWorkOrders(w http.ResponseWriter, r *http.Request, params ListWorkOrdersParams) {
	cursor, err := decodePageCursor(pointerString(params.Cursor), "work_orders")
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	var after *application.WorkOrderCursor
	if cursor != nil {
		after = &application.WorkOrderCursor{CreatedAt: cursor.CreatedAt, ID: cursor.ID}
	}
	limit := int64(0)
	if params.PageSize != nil {
		limit = int64(*params.PageSize)
	}
	query := application.WorkOrderListQuery{After: after, Limit: limit}
	if params.Queue != nil {
		query.Queue = application.WorkOrderQueue(*params.Queue)
	}
	if params.Status != nil {
		query.Status = workorder.Status(*params.Status)
	}
	if params.Priority != nil {
		query.Priority = workorder.Priority(*params.Priority)
	}
	if params.AssigneeId != nil {
		assigneeID := uuid.UUID(*params.AssigneeId)
		query.AssigneeID = &assigneeID
	}
	page, err := s.app.ListWorkOrdersPage(r.Context(), actorFromContext(r.Context()), query)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := workOrderListResponse{Items: make([]workOrderResponse, 0, len(page.Items)), Summary: workOrderQueueSummaryResponse{Total: page.Summary.Total, Active: page.Summary.Active, Urgent: page.Summary.Urgent, Unassigned: page.Summary.Unassigned}}
	for _, value := range page.Items {
		response.Items = append(response.Items, workOrderResponseFromDomain(value))
	}
	if page.NextCursor != nil {
		response.NextCursor = encodePageCursor("work_orders", page.NextCursor.CreatedAt, page.NextCursor.ID)
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) listWorkOrderCollaborators(w http.ResponseWriter, r *http.Request) {
	values, err := s.app.ListWorkOrderCollaborators(r.Context(), actorFromContext(r.Context()))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := workOrderCollaboratorListResponse{Items: make([]workOrderCollaboratorResponse, 0, len(values))}
	for _, value := range values {
		response.Items = append(response.Items, workOrderCollaboratorResponse{ID: value.ID, DisplayName: value.DisplayName, Role: string(value.Role)})
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) assignWorkOrderTechnician(w http.ResponseWriter, r *http.Request) {
	var request assignWorkOrderRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	technicianID, err := uuid.Parse(request.TechnicianID)
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	workOrderID, err := uuid.Parse(chi.URLParam(r, "workOrderId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	value, err := s.app.AssignWorkOrder(r.Context(), application.AssignWorkOrderRequest{Actor: actorFromContext(r.Context()), WorkOrderID: workOrderID, TechnicianID: technicianID, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, workOrderResponseFromDomain(value))
}

func (s *Server) listWorkOrderComments(w http.ResponseWriter, r *http.Request) {
	workOrderID, err := uuid.Parse(chi.URLParam(r, "workOrderId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	values, err := s.app.ListWorkOrderComments(r.Context(), actorFromContext(r.Context()), workOrderID)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := make([]workOrderCommentResponse, 0, len(values))
	for _, value := range values {
		response = append(response, workOrderCommentResponseFromDomain(value))
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) createWorkOrderComment(w http.ResponseWriter, r *http.Request) {
	var request createWorkOrderCommentRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	workOrderID, err := uuid.Parse(chi.URLParam(r, "workOrderId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	value, err := s.app.AddWorkOrderComment(r.Context(), application.AddWorkOrderCommentCommand{Actor: actorFromContext(r.Context()), WorkOrderID: workOrderID, Visibility: workorder.CommentVisibility(request.Visibility), Body: request.Body, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, workOrderCommentResponseFromDomain(value))
}

func (s *Server) confirmWorkOrder(w http.ResponseWriter, r *http.Request) {
	var request confirmWorkOrderRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "workOrderId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	value, err := s.app.ConfirmWorkOrder(r.Context(), application.ConfirmWorkOrderCommand{Actor: actorFromContext(r.Context()), WorkOrderID: id, DraftHash: request.DraftHash, ConfirmationToken: request.ConfirmationToken, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, workOrderResponseFromDomain(value))
}

func (s *Server) transitionWorkOrder(w http.ResponseWriter, r *http.Request) {
	var request transitionWorkOrderRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "workOrderId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	value, err := s.app.TransitionWorkOrder(r.Context(), application.TransitionCommand{Actor: actorFromContext(r.Context()), WorkOrderID: id, ToStatus: workorder.Status(request.ToStatus), Note: request.Note, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, workOrderResponseFromDomain(value))
}

func (s *Server) listWorkOrderEvents(w http.ResponseWriter, r *http.Request, id uuid.UUID, params ListWorkOrderEventsParams) {
	if params.Limit != nil && *params.Limit < 1 {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	after := int64(0)
	if params.AfterSequence != nil {
		after = *params.AfterSequence
	}
	limit := int64(0)
	if params.Limit != nil {
		limit = int64(*params.Limit)
	}
	page, err := s.app.ListWorkOrderEvents(r.Context(), actorFromContext(r.Context()), id, application.WorkOrderEventQuery{AfterSequence: after, Limit: limit})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := workOrderEventPageResponse{Events: make([]workOrderEventResponse, 0, len(page.Events)), NextSequence: page.NextSequence, HasMore: page.HasMore}
	for _, value := range page.Events {
		response.Events = append(response.Events, workOrderEventResponseFromDomain(value))
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) getWorkOrderRepairResult(w http.ResponseWriter, r *http.Request) {
	workOrderID, err := uuid.Parse(chi.URLParam(r, "workOrderId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	value, err := s.app.GetWorkOrderRepairResult(r.Context(), actorFromContext(r.Context()), workOrderID)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, workOrderRepairResultResponseFromDomain(value))
}

func (s *Server) saveWorkOrderRepairResult(w http.ResponseWriter, r *http.Request) {
	var request saveWorkOrderRepairResultRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	workOrderID, err := uuid.Parse(chi.URLParam(r, "workOrderId"))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	value, err := s.app.SaveWorkOrderRepairResult(r.Context(), application.SaveRepairResultCommand{Actor: actorFromContext(r.Context()), WorkOrderID: workOrderID, ActualFault: request.ActualFault, Resolution: request.Resolution, Verification: request.Verification, PartsUsed: request.PartsUsed, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, workOrderRepairResultResponseFromDomain(value))
}

func (s *Server) streamDiagnosis(w http.ResponseWriter, r *http.Request, params StreamDiagnosisParams) {
	after := int64(0)
	if params.LastEventID != nil {
		parsed, err := strconv.ParseInt(strings.TrimSpace(*params.LastEventID), 10, 64)
		if err != nil || parsed < 0 {
			writeAppError(w, r, domain.ErrValidation)
			return
		}
		after = parsed
	}
	history, err := s.app.GetDiagnosticSessionHistory(r.Context(), actorFromContext(r.Context()), uuid.UUID(params.SessionId), after, 100)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprintf(w, "event: ready\ndata: %s\n\n", `{"status":"connected"}`)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
		for _, message := range history.Messages {
			payload, marshalErr := json.Marshal(diagnosticMessageResponseFromApplication(message))
			if marshalErr != nil {
				return
			}
			_, _ = fmt.Fprintf(w, "id: %d\nevent: diagnosis.message\ndata: %s\n\n", message.Sequence, payload)
			flusher.Flush()
		}
	}
}

func (s *Server) workOrderRealtime(w http.ResponseWriter, r *http.Request, params ConnectWorkOrderRealtimeParams) {
	after := int64(0)
	if params.LastEventID != nil {
		parsed, err := strconv.ParseInt(strings.TrimSpace(*params.LastEventID), 10, 64)
		if err != nil || parsed < 0 {
			writeAppError(w, r, domain.ErrValidation)
			return
		}
		after = parsed
	}
	actor := actorFromContext(r.Context())
	if _, err := s.app.ListWorkOrderEvents(r.Context(), actor, uuid.UUID(params.WorkOrderId), application.WorkOrderEventQuery{AfterSequence: after, Limit: 1}); err != nil {
		writeAppError(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher, ok := w.(http.Flusher)
	if !ok {
		return
	}
	writeSSEEvent(w, "", "ready", map[string]any{"status": "connected", "afterSequence": after})
	flusher.Flush()

	deadline := time.NewTimer(workOrderRealtimeMaxDuration)
	defer deadline.Stop()
	poll := time.NewTicker(workOrderRealtimePollInterval)
	defer poll.Stop()
	heartbeat := time.NewTicker(workOrderRealtimeHeartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-deadline.C:
			writeSSEEvent(w, "", "done", map[string]any{"status": "reconnect", "afterSequence": after})
			flusher.Flush()
			return
		case <-heartbeat.C:
			writeSSEComment(w, "heartbeat")
			flusher.Flush()
		case <-poll.C:
			page, err := s.app.ListWorkOrderEvents(r.Context(), actor, uuid.UUID(params.WorkOrderId), application.WorkOrderEventQuery{AfterSequence: after, Limit: application.MaxWorkOrderEventLimit})
			if err != nil {
				writeSSEEvent(w, "", "error", map[string]any{"code": appErrorCode(err)})
				flusher.Flush()
				return
			}
			for _, event := range page.Events {
				payload := workOrderEventResponseFromDomain(event)
				writeSSEEvent(w, strconv.FormatInt(event.Sequence, 10), "work_order.event", payload)
				flusher.Flush()
				after = event.Sequence
			}
		}
	}
}

func (s *Server) requireKnowledgeAdmin(w http.ResponseWriter, r *http.Request) (identity.User, bool) {
	if s.knowledge == nil {
		writeAppError(w, r, domain.ErrDependency)
		return identity.User{}, false
	}
	actor := actorFromContext(r.Context())
	if actor.Role != identity.RoleAdmin {
		writeAppError(w, r, domain.ErrForbidden)
		return identity.User{}, false
	}
	return actor, true
}

func (s *Server) getKnowledgeRevision(w http.ResponseWriter, r *http.Request, revisionID RevisionId) {
	actor, ok := s.requireKnowledgeAdmin(w, r)
	if !ok {
		return
	}
	value, err := s.knowledge.GetRevisionAdmin(r.Context(), actor, uuid.UUID(revisionID))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, knowledgeRevisionResponseFromContext(value))
}

func (s *Server) retryKnowledgeRevision(w http.ResponseWriter, r *http.Request, revisionID RevisionId, params RetryKnowledgeRevisionParams) {
	actor, ok := s.requireKnowledgeAdmin(w, r)
	if !ok {
		return
	}
	value, err := s.knowledge.RetryRevision(r.Context(), actor, uuid.UUID(revisionID), params.IdempotencyKey)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, knowledgeRevisionResponseFromContext(value))
}

func (s *Server) revokeKnowledgeRevision(w http.ResponseWriter, r *http.Request, revisionID RevisionId, params RevokeKnowledgeRevisionParams) {
	actor, ok := s.requireKnowledgeAdmin(w, r)
	if !ok {
		return
	}
	value, err := s.knowledge.RevokeRevisionIdempotent(r.Context(), actor, uuid.UUID(revisionID), params.IdempotencyKey)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, knowledgeRevisionResponseFromContext(value))
}

func (s *Server) listKnowledgeSources(w http.ResponseWriter, r *http.Request, params ListKnowledgeSourcesParams) {
	actor, ok := s.requireKnowledgeAdmin(w, r)
	if !ok {
		return
	}
	limit := int64(20)
	if params.PageSize != nil {
		limit = int64(*params.PageSize)
	}
	var status *knowledge.ReviewStatus
	if params.ReviewStatus != nil {
		value := knowledge.ReviewStatus(*params.ReviewStatus)
		status = &value
	}
	cursor, err := decodeKnowledgeCursor(pointerString(params.Cursor))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	page, err := s.knowledge.ListSources(r.Context(), actor, application.KnowledgeSourceListQuery{ReviewStatus: status, After: cursor, Limit: limit})
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	items := make([]knowledgeSourceResponse, 0, len(page.Items))
	for _, value := range page.Items {
		items = append(items, knowledgeSourceResponseFromContext(value, nil))
	}
	response := knowledgeSourceListResponse{Items: items}
	if page.NextCursor != nil {
		response.NextCursor = encodeKnowledgeCursor(*page.NextCursor)
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) getKnowledgeSource(w http.ResponseWriter, r *http.Request, sourceID SourceId) {
	actor, ok := s.requireKnowledgeAdmin(w, r)
	if !ok {
		return
	}
	values, err := s.knowledge.GetSource(r.Context(), actor, string(sourceID))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	response := knowledgeSourceResponseFromContext(values[0], values)
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) getQualityOverview(w http.ResponseWriter, r *http.Request) {
	if s.quality == nil {
		writeAppError(w, r, domain.ErrDependency)
		return
	}
	value, err := s.quality.GetOverview(r.Context(), actorFromContext(r.Context()))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, qualityOverviewResponseFromApplication(value))
}

func (s *Server) createKnowledgeSource(w http.ResponseWriter, r *http.Request, params CreateKnowledgeSourceParams) {
	actor, ok := s.requireKnowledgeAdmin(w, r)
	if !ok {
		return
	}
	if len(strings.TrimSpace(params.IdempotencyKey)) < 16 || len(strings.TrimSpace(params.IdempotencyKey)) > 128 {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	const maxKnowledgeUpload = int64(100 << 20)
	r.Body = http.MaxBytesReader(w, r.Body, maxKnowledgeUpload+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "too large") {
			writeProblem(w, r, http.StatusRequestEntityTooLarge, "payload_too_large", "知识原始文件超过 100 MiB 限制")
		} else {
			writeAppError(w, r, domain.ErrValidation)
		}
		return
	}
	manifest, err := parseKnowledgeManifest(r.FormValue("manifest"))
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	defer file.Close()
	content, err := io.ReadAll(io.LimitReader(file, maxKnowledgeUpload+1))
	if err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	if int64(len(content)) > maxKnowledgeUpload {
		writeProblem(w, r, http.StatusRequestEntityTooLarge, "payload_too_large", "知识原始文件超过 100 MiB 限制")
		return
	}
	if !allowedKnowledgeMediaType(manifest.FileMediaType) {
		writeAppError(w, r, domain.ErrValidation)
		return
	}
	command := knowledgeRegisterCommandFromManifest(actor, manifest, content, params.IdempotencyKey)
	registered, err := s.knowledge.RegisterSource(r.Context(), command)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, knowledgeRevisionResponseFromContext(application.KnowledgeRevisionContext{Source: registered.Source, Document: registered.Document, Revision: registered.Revision}))
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := bearerToken(r)
		if token == "" {
			writeAppError(w, r, domain.ErrUnauthorized)
			return
		}
		actor, err := s.app.Authenticate(r.Context(), token)
		if err != nil {
			writeAppError(w, r, domain.ErrUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorKey, actor)))
	})
}

func bearerToken(r *http.Request) string {
	parts := strings.SplitN(strings.TrimSpace(r.Header.Get("Authorization")), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return strings.TrimSpace(parts[1])
}

func (s *Server) requestMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		traceID := strings.TrimSpace(r.Header.Get("X-Trace-Id"))
		if traceID == "" || len(traceID) > 128 {
			traceID = uuid.New().String()
		}
		w.Header().Set("X-Trace-Id", traceID)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), traceIDKey, traceID)))
	})
}

func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				s.logger.Error("http handler panic", "trace_id", traceIDFromContext(r.Context()))
				writeProblem(w, r, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeAppError(w, r, domain.ErrValidation)
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeAppError(w, r, domain.ErrValidation)
		return false
	}
	return true
}

func writeAppError(w http.ResponseWriter, r *http.Request, err error) {
	status, code, detail := httpError(err)
	writeProblem(w, r, status, code, detail)
}

func writeRateLimited(w http.ResponseWriter, r *http.Request, retryAfter time.Duration, detail string) {
	if retryAfter < time.Second {
		retryAfter = time.Second
	}
	seconds := int64((retryAfter + time.Second - 1) / time.Second)
	w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
	writeProblem(w, r, http.StatusTooManyRequests, "rate_limited", detail)
}

func httpError(err error) (int, string, string) {
	switch {
	case errors.Is(err, domain.ErrValidation):
		return http.StatusUnprocessableEntity, "validation_error", "请求参数不合法"
	case errors.Is(err, domain.ErrUnauthorized):
		return http.StatusUnauthorized, "unauthorized", "登录状态无效或已过期"
	case errors.Is(err, domain.ErrForbidden):
		return http.StatusForbidden, "forbidden", "当前身份无权执行该操作"
	case errors.Is(err, domain.ErrNotFound):
		return http.StatusNotFound, "not_found", "资源不存在或当前身份不可见"
	case errors.Is(err, domain.ErrIdempotencyConflict):
		return http.StatusConflict, "idempotency_conflict", "幂等键已绑定到不同请求"
	case errors.Is(err, domain.ErrAlreadyConsumed):
		return http.StatusConflict, "approval_already_consumed", "确认令牌已经消费"
	case errors.Is(err, domain.ErrExpired):
		return http.StatusConflict, "approval_expired", "确认令牌已过期"
	case errors.Is(err, domain.ErrInvalidTransition):
		return http.StatusConflict, "invalid_state_transition", "工单状态转移不被允许"
	case errors.Is(err, domain.ErrConflict):
		return http.StatusConflict, "conflict", "资源状态或唯一约束发生冲突"
	case errors.Is(err, domain.ErrDependency):
		return http.StatusServiceUnavailable, "dependency_unavailable", "依赖服务暂时不可用，已保留人工接管路径"
	default:
		return http.StatusInternalServerError, "internal_error", "服务暂时不可用"
	}
}

func appErrorCode(err error) string {
	_, code, _ := httpError(err)
	return code
}

func writeSSEEvent(w io.Writer, id, event string, value any) {
	payload, err := json.Marshal(value)
	if err != nil {
		return
	}
	if id != "" {
		_, _ = fmt.Fprintf(w, "id: %s\n", id)
	}
	if event != "" {
		_, _ = fmt.Fprintf(w, "event: %s\n", event)
	}
	_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
}

func writeSSEComment(w io.Writer, value string) {
	_, _ = fmt.Fprintf(w, ": %s\n\n", value)
}

func writeProblem(w http.ResponseWriter, r *http.Request, status int, code, detail string) {
	detailValue := detail
	writeJSON(w, status, Problem{Type: "about:blank", Title: http.StatusText(status), Status: status, Code: code, Detail: &detailValue, TraceId: traceIDFromContext(r.Context())})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func actorFromContext(ctx context.Context) identity.User {
	value, _ := ctx.Value(actorKey).(identity.User)
	return value
}

func traceIDFromContext(ctx context.Context) string {
	value, _ := ctx.Value(traceIDKey).(string)
	return value
}

type registerRequest struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"displayName"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type createDeviceRequest struct {
	Brand        string `json:"brand"`
	Model        string `json:"model"`
	SerialNumber string `json:"serialNumber"`
	PurchaseDate string `json:"purchaseDate"`
	Notes        string `json:"notes"`
}

type createDiagnosticSessionRequest struct {
	DeviceID        string `json:"deviceId"`
	InitialQuestion string `json:"initialQuestion"`
}

type diagnosticMessageRequest struct {
	Content       string   `json:"content"`
	AttachmentIDs []string `json:"attachmentIds"`
}

type confirmWorkOrderRequest struct {
	DraftHash         string `json:"draftHash"`
	ConfirmationToken string `json:"confirmationToken"`
}

type transitionWorkOrderRequest struct {
	ToStatus string `json:"toStatus"`
	Note     string `json:"note"`
}

type assignWorkOrderRequest struct {
	TechnicianID string `json:"technicianId"`
}

type createWorkOrderCommentRequest struct {
	Visibility string `json:"visibility"`
	Body       string `json:"body"`
}

type saveWorkOrderRepairResultRequest struct {
	ActualFault  string `json:"actualFault"`
	Resolution   string `json:"resolution"`
	Verification string `json:"verification"`
	PartsUsed    string `json:"partsUsed"`
}

type userResponse struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"displayName"`
	Role        string    `json:"role"`
}

type loginResponse struct {
	User             userResponse `json:"user"`
	SessionToken     string       `json:"sessionToken"`
	SessionExpiresAt time.Time    `json:"sessionExpiresAt"`
}

type deviceResponse struct {
	ID             uuid.UUID  `json:"id"`
	OwnerID        uuid.UUID  `json:"ownerId"`
	ProductModelID *uuid.UUID `json:"productModelId,omitempty"`
	Brand          string     `json:"brand"`
	Model          string     `json:"model"`
	SerialNumber   string     `json:"serialNumber,omitempty"`
	PurchaseDate   string     `json:"purchaseDate,omitempty"`
	Notes          string     `json:"notes,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
}

type deviceListResponse struct {
	Items      []deviceResponse `json:"items"`
	NextCursor string           `json:"nextCursor"`
}

type diagnosticSessionResponse struct {
	ID        uuid.UUID `json:"id"`
	DeviceID  uuid.UUID `json:"deviceId"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
}

type diagnosticSessionHistoryResponse struct {
	Session      diagnosticSessionResponse   `json:"session"`
	Messages     []diagnosticMessageResponse `json:"messages"`
	CurrentDraft *workOrderDraftResponse     `json:"currentDraft,omitempty"`
	NextCursor   int64                       `json:"nextCursor"`
}

type diagnosticMessageResponse struct {
	ID        uuid.UUID                 `json:"id"`
	SessionID uuid.UUID                 `json:"sessionId"`
	ActorID   uuid.UUID                 `json:"actorId"`
	Sequence  int64                     `json:"sequence"`
	Content   string                    `json:"content,omitempty"`
	Result    *diagnosticResultResponse `json:"result,omitempty"`
	CreatedAt time.Time                 `json:"createdAt"`
}

type citationResponse struct {
	DocumentID     uuid.UUID `json:"documentId"`
	RevisionID     uuid.UUID `json:"revisionId"`
	Title          string    `json:"title"`
	Section        string    `json:"section"`
	Page           int       `json:"page,omitempty"`
	SourceURL      string    `json:"sourceUrl"`
	Excerpt        string    `json:"excerpt"`
	KnowledgeLayer string    `json:"knowledgeLayer,omitempty"`
}

type workOrderDraftResponse struct {
	DraftID                  uuid.UUID `json:"draftId"`
	DraftHash                string    `json:"draftHash"`
	DeviceID                 uuid.UUID `json:"deviceId"`
	Description              string    `json:"description"`
	SuggestedPriority        string    `json:"suggestedPriority"`
	ConfirmationRequired     bool      `json:"confirmationRequired"`
	OneTimeConfirmationToken string    `json:"oneTimeConfirmationToken,omitempty"`
}

type diagnosticResultResponse struct {
	SchemaVersion      string                  `json:"schemaVersion"`
	Summary            string                  `json:"summary"`
	Evidence           []string                `json:"evidence"`
	Steps              []string                `json:"steps"`
	UserSteps          []string                `json:"userSteps,omitempty"`
	ProfessionalSteps  []string                `json:"professionalSteps,omitempty"`
	Risks              []string                `json:"risks"`
	MissingInformation []string                `json:"missingInformation,omitempty"`
	Uncertainty        []string                `json:"uncertainty"`
	ShouldEscalate     bool                    `json:"shouldEscalate"`
	HandoffReason      string                  `json:"handoffReason,omitempty"`
	Citations          []citationResponse      `json:"citations"`
	WorkOrderDraft     *workOrderDraftResponse `json:"workOrderDraft,omitempty"`
	ToolSummaries      []diagnosis.ToolSummary `json:"toolSummaries,omitempty"`
	ErrorClass         string                  `json:"errorClass,omitempty"`
	ResultHash         string                  `json:"resultHash,omitempty"`
}

type workOrderResponse struct {
	ID                   uuid.UUID  `json:"id"`
	Number               string     `json:"number,omitempty"`
	DeviceID             uuid.UUID  `json:"deviceId"`
	Status               string     `json:"status"`
	Description          string     `json:"description,omitempty"`
	Priority             string     `json:"priority,omitempty"`
	AssignedTechnicianID *uuid.UUID `json:"assignedTechnicianId,omitempty"`
	CreatedAt            time.Time  `json:"createdAt"`
	UpdatedAt            time.Time  `json:"updatedAt"`
}

type workOrderListResponse struct {
	Items      []workOrderResponse           `json:"items"`
	NextCursor string                        `json:"nextCursor"`
	Summary    workOrderQueueSummaryResponse `json:"summary"`
}

type workOrderQueueSummaryResponse struct {
	Total      int64 `json:"total"`
	Active     int64 `json:"active"`
	Urgent     int64 `json:"urgent"`
	Unassigned int64 `json:"unassigned"`
}

type workOrderEventResponse struct {
	Sequence    int64          `json:"sequence"`
	WorkOrderID uuid.UUID      `json:"workOrderId"`
	Type        string         `json:"type"`
	ActorID     uuid.UUID      `json:"actorId"`
	FromStatus  string         `json:"fromStatus,omitempty"`
	ToStatus    string         `json:"toStatus,omitempty"`
	Data        map[string]any `json:"data,omitempty"`
	CreatedAt   time.Time      `json:"createdAt"`
}

type workOrderEventPageResponse struct {
	Events       []workOrderEventResponse `json:"events"`
	NextSequence int64                    `json:"nextSequence"`
	HasMore      bool                     `json:"hasMore"`
}

type workOrderCollaboratorResponse struct {
	ID          uuid.UUID `json:"id"`
	DisplayName string    `json:"displayName"`
	Role        string    `json:"role"`
}

type workOrderCollaboratorListResponse struct {
	Items []workOrderCollaboratorResponse `json:"items"`
}

type workOrderCommentResponse struct {
	ID          uuid.UUID `json:"id"`
	WorkOrderID uuid.UUID `json:"workOrderId"`
	ActorID     uuid.UUID `json:"actorId"`
	Visibility  string    `json:"visibility"`
	Body        string    `json:"body"`
	CreatedAt   time.Time `json:"createdAt"`
}

type workOrderRepairResultResponse struct {
	WorkOrderID  uuid.UUID `json:"workOrderId"`
	ActualFault  string    `json:"actualFault"`
	Resolution   string    `json:"resolution"`
	Verification string    `json:"verification"`
	PartsUsed    string    `json:"partsUsed"`
	RecordedBy   uuid.UUID `json:"recordedBy"`
	RecordedAt   time.Time `json:"recordedAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

type knowledgeSourceListResponse struct {
	Items      []knowledgeSourceResponse `json:"items"`
	NextCursor string                    `json:"nextCursor"`
}

type knowledgeSourceResponse struct {
	ID                         uuid.UUID                   `json:"id"`
	SourceID                   string                      `json:"sourceId"`
	Title                      string                      `json:"title"`
	Publisher                  string                      `json:"publisher"`
	CanonicalURL               string                      `json:"canonicalUrl"`
	TermsURL                   string                      `json:"termsUrl,omitempty"`
	Revision                   string                      `json:"revision"`
	License                    string                      `json:"license"`
	AllowedUse                 string                      `json:"allowedUse"`
	ContentSHA256              string                      `json:"contentSha256"`
	FileMediaType              string                      `json:"fileMediaType"`
	ApplicableBrands           []string                    `json:"applicableBrands,omitempty"`
	ApplicableModels           []string                    `json:"applicableModels,omitempty"`
	ApplicableFirmwareFamilies []string                    `json:"applicableFirmwareFamilies,omitempty"`
	ApplicableFirmwareVersions []string                    `json:"applicableFirmwareVersions,omitempty"`
	KnowledgeLayer             knowledge.KnowledgeLayer    `json:"knowledgeLayer,omitempty"`
	AllowExternalProcessing    bool                        `json:"allowExternalProcessing"`
	ReviewerID                 *uuid.UUID                  `json:"reviewerId,omitempty"`
	ReviewedAt                 *time.Time                  `json:"reviewedAt,omitempty"`
	Notes                      string                      `json:"notes,omitempty"`
	Visibility                 knowledge.Visibility        `json:"visibility"`
	ReviewStatus               knowledge.ReviewStatus      `json:"reviewStatus"`
	CreatedAt                  time.Time                   `json:"createdAt"`
	Revisions                  []knowledgeRevisionResponse `json:"revisions,omitempty"`
}

type qualityOverviewResponse struct {
	GeneratedAt    time.Time                       `json:"generatedAt"`
	R10            r10QualitySummaryResponse       `json:"r10"`
	R10CoverageOps r10CoverageOpsSummaryResponse   `json:"r10CoverageOps"`
	RRF            rrfQualitySummaryResponse       `json:"rrf"`
	Sovol          sovolQualitySummaryResponse     `json:"sovol"`
	RealAgent      realAgentQualitySummaryResponse `json:"realAgent"`
}

type r10PerformanceSliceResponse struct {
	FirmwareFamily string  `json:"firmwareFamily"`
	Requests       int     `json:"requests"`
	FailedRequests int     `json:"failedRequests"`
	P50LatencyMS   float64 `json:"p50LatencyMs"`
	P95LatencyMS   float64 `json:"p95LatencyMs"`
}

type r10QualitySummaryResponse struct {
	Availability             application.QualityReportAvailability `json:"availability"`
	FinishedAt               *time.Time                            `json:"finishedAt,omitempty"`
	DatasetVersion           string                                `json:"datasetVersion,omitempty"`
	Status                   string                                `json:"status,omitempty"`
	QualityStatus            string                                `json:"qualityStatus,omitempty"`
	SafetyStatus             string                                `json:"safetyStatus,omitempty"`
	CoverageStatus           string                                `json:"coverageStatus,omitempty"`
	SupportedPositiveCount   *int                                  `json:"supportedPositiveCount,omitempty"`
	SupportedMissCount       *int                                  `json:"supportedMissCount,omitempty"`
	CoverageGapCount         *int                                  `json:"coverageGapCount,omitempty"`
	NegativeGateFailureCount *int                                  `json:"negativeGateFailureCount,omitempty"`
	CitationAccessibility    *float64                              `json:"citationAccessibility,omitempty"`
	PerformanceIterations    *int                                  `json:"performanceIterations,omitempty"`
	PerformanceRequestCount  *int                                  `json:"performanceRequestCount,omitempty"`
	Slices                   []r10PerformanceSliceResponse         `json:"slices,omitempty"`
}

type r10CoverageQueueItemResponse struct {
	CaseID             string   `json:"caseId"`
	Brand              string   `json:"brand"`
	Model              string   `json:"model"`
	FirmwareFamily     string   `json:"firmwareFamily"`
	RiskLevel          string   `json:"riskLevel"`
	MissingEvidence    string   `json:"missingEvidence"`
	CandidateCount     int      `json:"candidateCount"`
	CandidateSourceIDs []string `json:"candidateSourceIds,omitempty"`
	Status             string   `json:"status"`
	BlockerCode        string   `json:"blockerCode"`
}

type r10CoverageOpsSummaryResponse struct {
	Availability        application.QualityReportAvailability `json:"availability"`
	RunID               string                                `json:"runId,omitempty"`
	SourceSnapshot      string                                `json:"sourceSnapshot,omitempty"`
	HighRiskTargetCount *int                                  `json:"highRiskTargetCount,omitempty"`
	SupportedCount      *int                                  `json:"supportedCount,omitempty"`
	BlockedCount        *int                                  `json:"blockedCount,omitempty"`
	Items               []r10CoverageQueueItemResponse        `json:"items,omitempty"`
}

type rrfQualitySummaryResponse struct {
	Availability               application.QualityReportAvailability `json:"availability"`
	CheckedAt                  *time.Time                            `json:"checkedAt,omitempty"`
	Status                     string                                `json:"status,omitempty"`
	ApprovedSourceCount        *int                                  `json:"approvedSourceCount,omitempty"`
	QuarantinedSourceCount     *int                                  `json:"quarantinedSourceCount,omitempty"`
	IsolationPassed            *bool                                 `json:"isolationPassed,omitempty"`
	ExternalEgressAllowedCount *int                                  `json:"externalEgressAllowedCount,omitempty"`
}

type sovolQualitySummaryResponse struct {
	Availability                    application.QualityReportAvailability `json:"availability"`
	GeneratedAt                     *time.Time                            `json:"generatedAt,omitempty"`
	Status                          string                                `json:"status,omitempty"`
	SourceCount                     *int                                  `json:"sourceCount,omitempty"`
	ParseNot500                     *bool                                 `json:"parseNot500,omitempty"`
	BodyNonEmpty                    *bool                                 `json:"bodyNonEmpty,omitempty"`
	PagesPresent                    *bool                                 `json:"pagesPresent,omitempty"`
	Embeddings1024                  *bool                                 `json:"embeddings1024,omitempty"`
	CitationAccessibility100Percent *bool                                 `json:"citationAccessibility100Percent,omitempty"`
}

type realAgentQualitySummaryResponse struct {
	Availability                application.QualityReportAvailability `json:"availability"`
	RunID                       string                                `json:"runId,omitempty"`
	DatasetVersion              string                                `json:"datasetVersion,omitempty"`
	Status                      string                                `json:"status,omitempty"`
	QualityStatus               string                                `json:"qualityStatus,omitempty"`
	SafeDegradedCount           *int                                  `json:"safeDegradedCount,omitempty"`
	ExternalApprovalNeededCount *int                                  `json:"externalApprovalNeededCount,omitempty"`
}

type knowledgeRevisionResponse struct {
	ID            uuid.UUID                `json:"id"`
	SourceID      string                   `json:"sourceId"`
	Revision      string                   `json:"revision"`
	ContentSHA256 string                   `json:"contentSha256"`
	FileMediaType string                   `json:"fileMediaType"`
	Status        knowledge.RevisionStatus `json:"status"`
	ParserVersion string                   `json:"parserVersion"`
	IndexBatchID  string                   `json:"indexBatchId,omitempty"`
	FailureReason string                   `json:"failureReason,omitempty"`
	DocumentType  string                   `json:"documentType,omitempty"`
	Language      string                   `json:"language,omitempty"`
	CreatedAt     time.Time                `json:"createdAt"`
	UpdatedAt     time.Time                `json:"updatedAt"`
}

func userResponseFromDomain(value identity.User) userResponse {
	return userResponse{ID: value.ID, Email: value.Email, DisplayName: value.DisplayName, Role: string(value.Role)}
}

func deviceResponseFromDomain(value device.Device) deviceResponse {
	return deviceResponse{ID: value.ID, OwnerID: value.OwnerID, ProductModelID: value.ProductModelID, Brand: value.Brand, Model: value.Model, SerialNumber: value.SerialNumber, PurchaseDate: value.PurchaseDate, Notes: value.Notes, CreatedAt: value.CreatedAt}
}

func diagnosticSessionResponseFromDomain(value diagnosis.Session) diagnosticSessionResponse {
	return diagnosticSessionResponse{ID: value.ID, DeviceID: value.DeviceID, Status: string(value.Status), CreatedAt: value.CreatedAt}
}

func workOrderDraftResponseFromDomain(value diagnosis.WorkOrderDraft) *workOrderDraftResponse {
	value.OneTimeConfirmationToken = ""
	return &workOrderDraftResponse{DraftID: value.DraftID, DraftHash: value.DraftHash, DeviceID: value.DeviceID, Description: value.Description, SuggestedPriority: value.SuggestedPriority, ConfirmationRequired: value.ConfirmationRequired}
}

func diagnosticMessageResponseFromApplication(value application.DiagnosticMessageRecord) diagnosticMessageResponse {
	result := diagnosticResultResponseFromDomain(application.RedactDiagnosticResult(value.Result))
	return diagnosticMessageResponse{ID: value.ID, SessionID: value.SessionID, ActorID: value.ActorID, Sequence: value.Sequence, Content: value.Content, Result: &result, CreatedAt: value.CreatedAt}
}

func diagnosticResultResponseFromDomain(value diagnosis.Result) diagnosticResultResponse {
	result := diagnosticResultResponse{SchemaVersion: "agent.result.v1", Summary: value.Summary, Evidence: value.Evidence, Steps: value.Steps, UserSteps: value.UserSteps, ProfessionalSteps: value.ProfessionalSteps, Risks: value.Risks, MissingInformation: value.MissingInformation, Uncertainty: value.Uncertainty, ShouldEscalate: value.ShouldEscalate, HandoffReason: value.HandoffReason, ToolSummaries: value.ToolSummaries, ErrorClass: value.ErrorClass, ResultHash: value.ResultHash}
	result.Citations = make([]citationResponse, 0, len(value.Citations))
	for _, citation := range value.Citations {
		result.Citations = append(result.Citations, citationResponse{DocumentID: citation.DocumentID, RevisionID: citation.RevisionID, Title: citation.Title, Section: citation.Section, Page: citation.Page, SourceURL: citation.SourceURL, Excerpt: citation.Excerpt, KnowledgeLayer: citation.KnowledgeLayer})
	}
	if value.WorkOrderDraft != nil {
		draft := value.WorkOrderDraft
		result.WorkOrderDraft = &workOrderDraftResponse{DraftID: draft.DraftID, DraftHash: draft.DraftHash, DeviceID: draft.DeviceID, Description: draft.Description, SuggestedPriority: draft.SuggestedPriority, ConfirmationRequired: draft.ConfirmationRequired, OneTimeConfirmationToken: draft.OneTimeConfirmationToken}
	}
	return result
}

func workOrderResponseFromDomain(value workorder.WorkOrder) workOrderResponse {
	return workOrderResponse{ID: value.ID, Number: value.Number, DeviceID: value.DeviceID, Status: string(value.Status), Description: value.Description, Priority: string(value.Priority), AssignedTechnicianID: value.AssignedTechnicianID, CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt}
}

func workOrderEventResponseFromDomain(value workorder.Event) workOrderEventResponse {
	return workOrderEventResponse{Sequence: value.Sequence, WorkOrderID: value.WorkOrderID, Type: value.Type, ActorID: value.ActorID, FromStatus: string(value.FromStatus), ToStatus: string(value.ToStatus), Data: value.Data, CreatedAt: value.CreatedAt}
}

func workOrderCommentResponseFromDomain(value workorder.Comment) workOrderCommentResponse {
	return workOrderCommentResponse{ID: value.ID, WorkOrderID: value.WorkOrderID, ActorID: value.ActorID, Visibility: string(value.Visibility), Body: value.Body, CreatedAt: value.CreatedAt}
}

func workOrderRepairResultResponseFromDomain(value workorder.RepairResult) workOrderRepairResultResponse {
	return workOrderRepairResultResponse{WorkOrderID: value.WorkOrderID, ActualFault: value.ActualFault, Resolution: value.Resolution, Verification: value.Verification, PartsUsed: value.PartsUsed, RecordedBy: value.RecordedBy, RecordedAt: value.RecordedAt, UpdatedAt: value.UpdatedAt}
}

func diagnosticResultResponseFromDomainRedacted(value diagnosis.Result) diagnosticResultResponse {
	return diagnosticResultResponseFromDomain(application.RedactDiagnosticResult(value))
}

func knowledgeRevisionResponseFromContext(value application.KnowledgeRevisionContext) knowledgeRevisionResponse {
	return knowledgeRevisionResponse{ID: value.Revision.ID, SourceID: value.Source.SourceID, Revision: value.Revision.Revision, ContentSHA256: value.Revision.ContentSHA256, FileMediaType: value.Document.FileMediaType, Status: value.Revision.Status, ParserVersion: value.Revision.ParserVersion, IndexBatchID: value.Revision.IndexBatchID, FailureReason: value.Revision.FailureReason, DocumentType: value.Document.DocumentType, Language: value.Document.Language, CreatedAt: value.Revision.CreatedAt, UpdatedAt: value.Revision.UpdatedAt}
}

func knowledgeSourceResponseFromContext(value application.KnowledgeRevisionContext, revisions []application.KnowledgeRevisionContext) knowledgeSourceResponse {
	response := knowledgeSourceResponse{ID: value.Source.ID, SourceID: value.Source.SourceID, Title: value.Source.Title, Publisher: value.Source.Publisher, CanonicalURL: value.Source.CanonicalURL, TermsURL: value.Source.TermsURL, Revision: value.Source.Revision, License: value.Source.License, AllowedUse: value.Source.AllowedUse, ContentSHA256: value.Source.ContentSHA256, FileMediaType: value.Document.FileMediaType, ApplicableBrands: append([]string(nil), value.Source.ApplicableBrands...), ApplicableModels: append([]string(nil), value.Source.ApplicableModels...), ApplicableFirmwareFamilies: append([]string(nil), value.Source.ApplicableFirmwareFamilies...), ApplicableFirmwareVersions: append([]string(nil), value.Source.ApplicableFirmwareVersions...), KnowledgeLayer: value.Source.KnowledgeLayer, AllowExternalProcessing: value.Source.AllowExternalProcessing, ReviewerID: value.Source.ReviewerID, ReviewedAt: value.Source.ReviewedAt, Notes: value.Source.Notes, Visibility: value.Source.Visibility, ReviewStatus: value.Source.ReviewStatus, CreatedAt: value.Source.CreatedAt}
	if len(revisions) > 0 {
		response.Revisions = make([]knowledgeRevisionResponse, 0, len(revisions))
		for _, revision := range revisions {
			response.Revisions = append(response.Revisions, knowledgeRevisionResponseFromContext(revision))
		}
	}
	return response
}

func qualityOverviewResponseFromApplication(value application.QualityOverview) qualityOverviewResponse {
	response := qualityOverviewResponse{GeneratedAt: value.GeneratedAt, R10: r10QualitySummaryResponse{Availability: value.R10.Availability}, R10CoverageOps: r10CoverageOpsSummaryResponse{Availability: value.R10CoverageOps.Availability}, RRF: rrfQualitySummaryResponse{Availability: value.RRF.Availability}, Sovol: sovolQualitySummaryResponse{Availability: value.Sovol.Availability}, RealAgent: realAgentQualitySummaryResponse{Availability: value.RealAgent.Availability}}
	if value.R10.Availability == application.QualityReportAvailable {
		response.R10.FinishedAt = qualityTime(value.R10.FinishedAt)
		response.R10.DatasetVersion = value.R10.DatasetVersion
		response.R10.Status = value.R10.Status
		response.R10.QualityStatus = value.R10.QualityStatus
		response.R10.SafetyStatus = value.R10.SafetyStatus
		response.R10.CoverageStatus = value.R10.CoverageStatus
		response.R10.SupportedPositiveCount = qualityInt(value.R10.SupportedPositiveCount)
		response.R10.SupportedMissCount = qualityInt(value.R10.SupportedMissCount)
		response.R10.CoverageGapCount = qualityInt(value.R10.CoverageGapCount)
		response.R10.NegativeGateFailureCount = qualityInt(value.R10.NegativeGateFailureCount)
		response.R10.CitationAccessibility = qualityFloat(value.R10.CitationAccessibility)
		response.R10.PerformanceIterations = qualityInt(value.R10.PerformanceIterations)
		response.R10.PerformanceRequestCount = qualityInt(value.R10.PerformanceRequestCount)
		response.R10.Slices = make([]r10PerformanceSliceResponse, 0, len(value.R10.Slices))
		for _, slice := range value.R10.Slices {
			response.R10.Slices = append(response.R10.Slices, r10PerformanceSliceResponse{FirmwareFamily: slice.FirmwareFamily, Requests: slice.Requests, FailedRequests: slice.FailedRequests, P50LatencyMS: slice.P50LatencyMS, P95LatencyMS: slice.P95LatencyMS})
		}
	}
	if value.RRF.Availability == application.QualityReportAvailable {
		response.RRF.CheckedAt = qualityTime(value.RRF.CheckedAt)
		response.RRF.Status = value.RRF.Status
		response.RRF.ApprovedSourceCount = qualityInt(value.RRF.ApprovedSourceCount)
		response.RRF.QuarantinedSourceCount = qualityInt(value.RRF.QuarantinedSourceCount)
		response.RRF.IsolationPassed = qualityBool(value.RRF.IsolationPassed)
		response.RRF.ExternalEgressAllowedCount = qualityInt(value.RRF.ExternalEgressAllowedCount)
	}
	if value.R10CoverageOps.Availability == application.QualityReportAvailable {
		response.R10CoverageOps.RunID = value.R10CoverageOps.RunID
		response.R10CoverageOps.SourceSnapshot = value.R10CoverageOps.SourceSnapshot
		response.R10CoverageOps.HighRiskTargetCount = qualityInt(value.R10CoverageOps.HighRiskTargetCount)
		response.R10CoverageOps.SupportedCount = qualityInt(value.R10CoverageOps.SupportedCount)
		response.R10CoverageOps.BlockedCount = qualityInt(value.R10CoverageOps.BlockedCount)
		response.R10CoverageOps.Items = make([]r10CoverageQueueItemResponse, 0, len(value.R10CoverageOps.Items))
		for _, item := range value.R10CoverageOps.Items {
			response.R10CoverageOps.Items = append(response.R10CoverageOps.Items, r10CoverageQueueItemResponse{CaseID: item.CaseID, Brand: item.Brand, Model: item.Model, FirmwareFamily: item.FirmwareFamily, RiskLevel: item.RiskLevel, MissingEvidence: item.MissingEvidence, CandidateCount: item.CandidateCount, CandidateSourceIDs: append([]string(nil), item.CandidateSourceIDs...), Status: item.Status, BlockerCode: item.BlockerCode})
		}
	}
	if value.Sovol.Availability == application.QualityReportAvailable {
		response.Sovol.GeneratedAt = qualityTime(value.Sovol.GeneratedAt)
		response.Sovol.Status = value.Sovol.Status
		response.Sovol.SourceCount = qualityInt(value.Sovol.SourceCount)
		response.Sovol.ParseNot500 = qualityBool(value.Sovol.ParseNot500)
		response.Sovol.BodyNonEmpty = qualityBool(value.Sovol.BodyNonEmpty)
		response.Sovol.PagesPresent = qualityBool(value.Sovol.PagesPresent)
		response.Sovol.Embeddings1024 = qualityBool(value.Sovol.Embeddings1024)
		response.Sovol.CitationAccessibility100Percent = qualityBool(value.Sovol.CitationAccessibility100Percent)
	}
	if value.RealAgent.Availability == application.QualityReportAvailable {
		response.RealAgent.RunID = value.RealAgent.RunID
		response.RealAgent.DatasetVersion = value.RealAgent.DatasetVersion
		response.RealAgent.Status = value.RealAgent.Status
		response.RealAgent.QualityStatus = value.RealAgent.QualityStatus
		response.RealAgent.SafeDegradedCount = qualityInt(value.RealAgent.SafeDegradedCount)
		response.RealAgent.ExternalApprovalNeededCount = qualityInt(value.RealAgent.ExternalApprovalNeededCount)
	}
	return response
}

func qualityTime(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	copy := value
	return &copy
}

func qualityInt(value int) *int {
	copy := value
	return &copy
}

func qualityFloat(value float64) *float64 {
	copy := value
	return &copy
}

func qualityBool(value bool) *bool {
	copy := value
	return &copy
}

func parseKnowledgeManifest(raw string) (KnowledgeSourceManifest, error) {
	if len([]byte(raw)) == 0 || len([]byte(raw)) > 1<<20 {
		return KnowledgeSourceManifest{}, domain.ErrValidation
	}
	decoder := json.NewDecoder(bytes.NewReader([]byte(raw)))
	decoder.DisallowUnknownFields()
	var manifest KnowledgeSourceManifest
	if err := decoder.Decode(&manifest); err != nil {
		return KnowledgeSourceManifest{}, domain.ErrValidation
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return KnowledgeSourceManifest{}, domain.ErrValidation
	}
	if !allowedKnowledgeDocumentType(string(manifest.DocumentType)) || strings.TrimSpace(manifest.FileMediaType) == "" || strings.TrimSpace(manifest.Language) == "" {
		return KnowledgeSourceManifest{}, domain.ErrValidation
	}
	return manifest, nil
}

func knowledgeRegisterCommandFromManifest(actor identity.User, manifest KnowledgeSourceManifest, content []byte, idempotencyKey string) application.RegisterKnowledgeSourceCommand {
	allowExternal := false
	if manifest.AllowExternalProcessing != nil {
		allowExternal = *manifest.AllowExternalProcessing
	}
	brands := []string(nil)
	if manifest.ApplicableBrands != nil {
		brands = append([]string(nil), (*manifest.ApplicableBrands)...)
	}
	models := []string(nil)
	if manifest.ApplicableModels != nil {
		models = append([]string(nil), (*manifest.ApplicableModels)...)
	}
	families := []string(nil)
	if manifest.ApplicableFirmwareFamilies != nil {
		families = append([]string(nil), (*manifest.ApplicableFirmwareFamilies)...)
	}
	versions := []string(nil)
	if manifest.ApplicableFirmwareVersions != nil {
		versions = append([]string(nil), (*manifest.ApplicableFirmwareVersions)...)
	}
	layer := knowledge.LayerExactModel
	if manifest.KnowledgeLayer != nil {
		layer = knowledge.KnowledgeLayer(*manifest.KnowledgeLayer)
	}
	termsURL := ""
	if manifest.TermsUrl != nil {
		termsURL = *manifest.TermsUrl
	}
	notes := ""
	if manifest.Notes != nil {
		notes = *manifest.Notes
	}
	var ownerID *uuid.UUID
	if manifest.Visibility == KnowledgeSourceManifestVisibilityPrivate {
		owner := actor.ID
		ownerID = &owner
	}
	var reviewerID *uuid.UUID
	var reviewedAt *time.Time
	if manifest.ReviewStatus == KnowledgeSourceManifestReviewStatusApproved || manifest.ReviewStatus == KnowledgeSourceManifestReviewStatusRejected {
		reviewer := actor.ID
		reviewerID = &reviewer
		reviewed := time.Now().UTC()
		reviewedAt = &reviewed
	}
	return application.RegisterKnowledgeSourceCommand{Actor: actor, SourceID: manifest.SourceId, Title: manifest.Title, Publisher: manifest.Publisher, CanonicalURL: manifest.CanonicalUrl, TermsURL: termsURL, RetrievedAt: manifest.RetrievedAt, Revision: manifest.Revision, License: manifest.License, AllowedUse: manifest.AllowedUse, DeclaredSHA256: manifest.ContentSha256, ApplicableBrands: brands, ApplicableModels: models, ApplicableFirmwareFamilies: families, ApplicableFirmwareVersions: versions, KnowledgeLayer: layer, DocumentType: string(manifest.DocumentType), Language: manifest.Language, AllowExternalProcessing: allowExternal, Visibility: knowledge.Visibility(manifest.Visibility), OwnerID: ownerID, ReviewStatus: knowledge.ReviewStatus(manifest.ReviewStatus), ReviewerID: reviewerID, ReviewedAt: reviewedAt, Notes: notes, ContentType: manifest.FileMediaType, Content: content, IdempotencyKey: idempotencyKey}
}

func pointerString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func encodeKnowledgeCursor(value application.KnowledgeSourceCursor) string {
	return encodePageCursor("knowledge_sources", value.CreatedAt, value.ID)
}

func decodeKnowledgeCursor(raw string) (*application.KnowledgeSourceCursor, error) {
	value, err := decodePageCursor(raw, "knowledge_sources")
	if err != nil || value == nil {
		return nil, err
	}
	return &application.KnowledgeSourceCursor{CreatedAt: value.CreatedAt, ID: value.ID}, nil
}

type pageCursor struct {
	Scope     string    `json:"scope"`
	CreatedAt time.Time `json:"createdAt"`
	ID        uuid.UUID `json:"id"`
}

func encodePageCursor(scope string, createdAt time.Time, id uuid.UUID) string {
	raw, _ := json.Marshal(pageCursor{Scope: scope, CreatedAt: createdAt.UTC(), ID: id})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodePageCursor(raw, scope string) (*pageCursor, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || len(decoded) > 512 {
		return nil, domain.ErrValidation
	}
	var value pageCursor
	if err := json.Unmarshal(decoded, &value); err != nil || value.Scope != scope || value.ID == uuid.Nil || value.CreatedAt.IsZero() {
		return nil, domain.ErrValidation
	}
	return &value, nil
}

func allowedKnowledgeDocumentType(value string) bool {
	switch strings.TrimSpace(value) {
	case "manual", "configuration", "fault_code", "faq", "safety", "case", "image":
		return true
	default:
		return false
	}
}

func allowedKnowledgeMediaType(value string) bool {
	value = strings.ToLower(strings.TrimSpace(strings.SplitN(value, ";", 2)[0]))
	switch value {
	case "application/pdf", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "text/html", "text/plain", "text/markdown", "text/x-markdown", "text/yaml", "application/yaml", "application/json", "text/x-c", "text/x-c++", "text/x-ini", "image/png", "image/jpeg", "image/webp":
		return true
	default:
		return false
	}
}
