package httpadapter

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
)

type Server struct {
	app                       *application.Service
	knowledge                 *application.KnowledgeService
	attachments               *application.AttachmentService
	tasks                     *application.TaskService
	quality                   *application.QualityReportService
	releaseProvenance         *application.CapabilityReleaseProvenanceService
	logger                    *slog.Logger
	metrics                   *serverMetrics
	loginLimiter              *loginRateLimiter
	registrationLimiter       *loginRateLimiter
	diagnosticLimiter         *loginRateLimiter
	diagnosticConcurrency     *actorConcurrencyLimiter
	diagnosticSlots           chan struct{}
	knowledgeUploadMaxBytes   int64
	knowledgeManifestMaxBytes int64
	attachmentMaxBytes        int64
}

type ServerOptions struct {
	DatabaseWaitSeconds            func() float64
	OldestParseWaitSeconds         func(context.Context) (float64, error)
	LoginRateLimitPerMinute        int
	RegistrationRateLimitPerMinute int
	DiagnosticRateLimitPerMinute   int
	DiagnosticConcurrencyPerActor  int
	DiagnosticMaxConcurrent        int
	KnowledgeUploadMaxBytes        int64
	KnowledgeManifestMaxBytes      int64
	QualityReports                 *application.QualityReportService
	CapabilityReleaseProvenance    *application.CapabilityReleaseProvenanceService
	Attachments                    *application.AttachmentService
	AttachmentMaxBytes             int64
	Tasks                          *application.TaskService
}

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
	knowledgeUploadMaxBytes := options.KnowledgeUploadMaxBytes
	if knowledgeUploadMaxBytes <= 0 {
		knowledgeUploadMaxBytes = defaultKnowledgeUploadMaxBytes
	}
	knowledgeManifestMaxBytes := options.KnowledgeManifestMaxBytes
	if knowledgeManifestMaxBytes <= 0 {
		knowledgeManifestMaxBytes = defaultKnowledgeManifestMaxBytes
	}
	attachmentMaxBytes := options.AttachmentMaxBytes
	if attachmentMaxBytes <= 0 {
		attachmentMaxBytes = defaultAttachmentMaxBytes
	}
	if options.DiagnosticMaxConcurrent <= 0 {
		options.DiagnosticMaxConcurrent = 2
	}
	metrics := newServerMetrics()
	if options.DatabaseWaitSeconds != nil {
		metrics.registerDatabaseWait(options.DatabaseWaitSeconds)
	}
	if options.OldestParseWaitSeconds != nil {
		metrics.registerOldestParseWait(options.OldestParseWaitSeconds, 300*time.Millisecond)
	}
	if knowledge != nil {
		knowledge.SetRetrievalObserver(metrics.recordRetrieval)
	}
	app.SetAgentRunObserver(metrics)
	server := &Server{
		app: app, knowledge: knowledge, attachments: options.Attachments, tasks: options.Tasks, quality: options.QualityReports, releaseProvenance: options.CapabilityReleaseProvenance, logger: logger, metrics: metrics,
		loginLimiter: newLoginRateLimiter(options.LoginRateLimitPerMinute), registrationLimiter: newRateLimiter(options.RegistrationRateLimitPerMinute, 5),
		diagnosticLimiter: newRateLimiter(options.DiagnosticRateLimitPerMinute, 10), diagnosticConcurrency: newActorConcurrencyLimiter(options.DiagnosticConcurrencyPerActor),
		diagnosticSlots:         make(chan struct{}, options.DiagnosticMaxConcurrent),
		knowledgeUploadMaxBytes: knowledgeUploadMaxBytes, knowledgeManifestMaxBytes: knowledgeManifestMaxBytes, attachmentMaxBytes: attachmentMaxBytes,
	}
	router := chi.NewRouter()
	router.Use(server.requestMiddleware, server.recoverMiddleware, server.metricsMiddleware)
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

type contractServer struct {
	server *Server
}

func (s *contractServer) GetHealth(w http.ResponseWriter, r *http.Request)    { s.server.health(w, r) }
func (s *contractServer) GetReadiness(w http.ResponseWriter, r *http.Request) { s.server.ready(w, r) }
func (s *contractServer) Login(w http.ResponseWriter, r *http.Request)        { s.server.login(w, r) }
func (s *contractServer) Logout(w http.ResponseWriter, r *http.Request)       { s.server.logout(w, r) }
func (s *contractServer) Register(w http.ResponseWriter, r *http.Request)     { s.server.register(w, r) }
func (s *contractServer) GetMetrics(w http.ResponseWriter, r *http.Request) {
	if !requireLoopback(w, r) {
		return
	}
	s.server.metrics.Handler().ServeHTTP(w, r)
}
func (s *contractServer) ListDevices(w http.ResponseWriter, r *http.Request, params ListDevicesParams) {
	s.server.listDevices(w, r, params)
}
func (s *contractServer) CreateDevice(w http.ResponseWriter, r *http.Request) {
	s.server.createDevice(w, r)
}
func (s *contractServer) ListDeviceDiagnosticCapabilities(w http.ResponseWriter, r *http.Request, deviceID openapi_types.UUID) {
	s.server.listDeviceDiagnosticCapabilities(w, r, uuid.UUID(deviceID))
}
func (s *contractServer) PutDiagnosticMessageOutcome(w http.ResponseWriter, r *http.Request, messageID openapi_types.UUID) {
	s.server.putDiagnosticMessageOutcome(w, r, uuid.UUID(messageID))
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
func (s *contractServer) GetDiagnosticOutcomeSummary(w http.ResponseWriter, r *http.Request) {
	s.server.getDiagnosticOutcomeSummary(w, r)
}
func (s *contractServer) GetWorkOrderRepairSummary(w http.ResponseWriter, r *http.Request) {
	s.server.getWorkOrderRepairSummary(w, r)
}
func (s *contractServer) GetQualityReleaseProvenance(w http.ResponseWriter, r *http.Request) {
	s.server.getQualityReleaseProvenance(w, r)
}
func (s *contractServer) ListDiagnosticSessionAttachments(w http.ResponseWriter, r *http.Request, sessionID SessionId, params ListDiagnosticSessionAttachmentsParams) {
	s.server.listDiagnosticSessionAttachments(w, r, sessionID, params)
}
func (s *contractServer) UploadDiagnosticSessionAttachment(w http.ResponseWriter, r *http.Request, sessionID SessionId, params UploadDiagnosticSessionAttachmentParams) {
	s.server.uploadDiagnosticSessionAttachment(w, r, sessionID, params)
}
func (s *contractServer) GetDiagnosticAttachment(w http.ResponseWriter, r *http.Request, attachmentID AttachmentId) {
	s.server.getDiagnosticAttachment(w, r, attachmentID)
}
func (s *contractServer) DownloadDiagnosticAttachment(w http.ResponseWriter, r *http.Request, attachmentID AttachmentId) {
	s.server.downloadDiagnosticAttachment(w, r, attachmentID)
}
func (s *contractServer) ListWorkOrderAttachments(w http.ResponseWriter, r *http.Request, workOrderID WorkOrderId, params ListWorkOrderAttachmentsParams) {
	s.server.listWorkOrderAttachments(w, r, workOrderID, params)
}
func (s *contractServer) UploadWorkOrderAttachment(w http.ResponseWriter, r *http.Request, workOrderID WorkOrderId, params UploadWorkOrderAttachmentParams) {
	s.server.uploadWorkOrderAttachment(w, r, workOrderID, params)
}
func (s *contractServer) ListAdminTasks(w http.ResponseWriter, r *http.Request, params ListAdminTasksParams) {
	s.server.listAdminTasks(w, r, params)
}
func (s *contractServer) GetAdminTask(w http.ResponseWriter, r *http.Request, taskID TaskId) {
	s.server.getAdminTask(w, r, taskID)
}
func (s *contractServer) RetryAdminTask(w http.ResponseWriter, r *http.Request, taskID TaskId, params RetryAdminTaskParams) {
	s.server.retryAdminTask(w, r, taskID, params)
}

var _ ServerInterface = (*contractServer)(nil)
