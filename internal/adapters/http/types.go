package httpadapter

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/attachment"
	"github.com/2116657276/DevicePilot/internal/domain/device"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
)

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
	DeviceID string `json:"deviceId"`
}

type diagnosticMessageRequest struct {
	Content       string   `json:"content"`
	AttachmentIDs []string `json:"attachmentIds"`
}

type diagnosticAttachmentResponse struct {
	ID            uuid.UUID  `json:"id"`
	SessionID     *uuid.UUID `json:"sessionId,omitempty"`
	WorkOrderID   *uuid.UUID `json:"workOrderId,omitempty"`
	FileName      string     `json:"fileName"`
	MediaType     string     `json:"mediaType"`
	SizeBytes     int64      `json:"sizeBytes"`
	SHA256        string     `json:"sha256"`
	Status        string     `json:"status"`
	TaskID        *int64     `json:"taskId,omitempty"`
	FailureReason string     `json:"failureReason,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	ProcessedAt   *time.Time `json:"processedAt,omitempty"`
}

type diagnosticAttachmentListResponse struct {
	Items      []diagnosticAttachmentResponse `json:"items"`
	NextCursor string                         `json:"nextCursor"`
}

type diagnosticAttachmentDownloadResponse struct {
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type adminTaskResponse struct {
	ID          int64      `json:"id"`
	Kind        string     `json:"kind"`
	State       string     `json:"state"`
	Attempt     int        `json:"attempt"`
	MaxAttempts int        `json:"maxAttempts"`
	CreatedAt   time.Time  `json:"createdAt"`
	ScheduledAt *time.Time `json:"scheduledAt,omitempty"`
	AttemptedAt *time.Time `json:"attemptedAt,omitempty"`
	FinalizedAt *time.Time `json:"finalizedAt,omitempty"`
	ErrorClass  string     `json:"errorClass,omitempty"`
	Retryable   bool       `json:"retryable"`
}

type adminTaskListResponse struct {
	Items      []adminTaskResponse `json:"items"`
	NextCursor string              `json:"nextCursor"`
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

type deviceDiagnosticCapabilityResponse struct {
	CapabilityID   string `json:"capabilityId"`
	Intent         string `json:"intent"`
	IntentLabel    string `json:"intentLabel"`
	FirmwareFamily string `json:"firmwareFamily"`
	KnowledgeLayer string `json:"knowledgeLayer"`
	RiskLevel      string `json:"riskLevel"`
}

type deviceDiagnosticCapabilityListResponse struct {
	Items []deviceDiagnosticCapabilityResponse `json:"items"`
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
	ID        uuid.UUID                          `json:"id"`
	SessionID uuid.UUID                          `json:"sessionId"`
	ActorID   uuid.UUID                          `json:"actorId"`
	Sequence  int64                              `json:"sequence"`
	Content   string                             `json:"content,omitempty"`
	Result    *diagnosticResultResponse          `json:"result,omitempty"`
	Outcome   *diagnosticOutcomeFeedbackResponse `json:"outcome,omitempty"`
	CreatedAt time.Time                          `json:"createdAt"`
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

type diagnosticCapabilityScopeResponse struct {
	Category       string `json:"category"`
	Brand          string `json:"brand"`
	Model          string `json:"model"`
	FirmwareFamily string `json:"firmwareFamily"`
	KnowledgeLayer string `json:"knowledgeLayer"`
}

type diagnosticCapabilitySummaryResponse struct {
	SchemaVersion string                             `json:"schemaVersion"`
	ManifestID    string                             `json:"manifestId"`
	CapabilityID  string                             `json:"capabilityId,omitempty"`
	Status        string                             `json:"status"`
	Intent        string                             `json:"intent,omitempty"`
	Scope         *diagnosticCapabilityScopeResponse `json:"scope,omitempty"`
	Reason        string                             `json:"reason"`
	NextQuestions []string                           `json:"nextQuestions"`
}

type evidenceAssessmentResponse struct {
	SchemaVersion         string `json:"schemaVersion"`
	Status                string `json:"status"`
	CapabilityID          string `json:"capabilityId,omitempty"`
	CitationCount         int    `json:"citationCount"`
	RequiredCitationCount int    `json:"requiredCitationCount"`
	Reason                string `json:"reason"`
}

type diagnosticOutcomeFeedbackResponse struct {
	MessageID  uuid.UUID         `json:"messageId"`
	ResultHash string            `json:"resultHash"`
	Outcome    diagnosis.Outcome `json:"outcome"`
}

type diagnosticOutcomeRequest struct {
	Outcome diagnosis.Outcome `json:"outcome"`
}

type diagnosticOutcomeBucketResponse struct {
	ManifestID       string            `json:"manifestId"`
	CapabilityID     string            `json:"capabilityId"`
	CapabilityStatus string            `json:"capabilityStatus"`
	EvidenceStatus   string            `json:"evidenceStatus"`
	Outcome          diagnosis.Outcome `json:"outcome"`
	Count            int               `json:"count"`
}

type diagnosticOutcomeSummaryResponse struct {
	TotalCount              int                               `json:"totalCount"`
	ResolvedCount           int                               `json:"resolvedCount"`
	StillInvestigatingCount int                               `json:"stillInvestigatingCount"`
	NeedsHandoffCount       int                               `json:"needsHandoffCount"`
	ReviewCandidateCount    int                               `json:"reviewCandidateCount"`
	Observational           bool                              `json:"observational"`
	Buckets                 []diagnosticOutcomeBucketResponse `json:"buckets"`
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

type diagnosticRetrievalResponse struct {
	Mode            knowledge.RetrievalMode      `json:"mode"`
	Reason          string                       `json:"reason,omitempty"`
	FallbackReasons []knowledge.EmbeddingFailure `json:"fallbackReasons,omitempty"`
}

type diagnosticResultResponse struct {
	Retrieval            *diagnosticRetrievalResponse         `json:"retrieval,omitempty"`
	MessageID            *uuid.UUID                           `json:"messageId,omitempty"`
	SchemaVersion        string                               `json:"schemaVersion"`
	Summary              string                               `json:"summary"`
	Evidence             []string                             `json:"evidence"`
	Steps                []string                             `json:"steps"`
	UserSteps            []string                             `json:"userSteps,omitempty"`
	ProfessionalSteps    []string                             `json:"professionalSteps,omitempty"`
	Risks                []string                             `json:"risks"`
	MissingInformation   []string                             `json:"missingInformation,omitempty"`
	ConfirmedInformation []string                             `json:"confirmedInformation,omitempty"`
	NextQuestions        []string                             `json:"nextQuestions,omitempty"`
	Uncertainty          []string                             `json:"uncertainty"`
	Capability           *diagnosticCapabilitySummaryResponse `json:"capability,omitempty"`
	EvidenceAssessment   *evidenceAssessmentResponse          `json:"evidenceAssessment,omitempty"`
	ShouldEscalate       bool                                 `json:"shouldEscalate"`
	HandoffReason        string                               `json:"handoffReason,omitempty"`
	Citations            []citationResponse                   `json:"citations"`
	WorkOrderDraft       *workOrderDraftResponse              `json:"workOrderDraft,omitempty"`
	ToolSummaries        []diagnosis.ToolSummary              `json:"toolSummaries,omitempty"`
	ErrorClass           string                               `json:"errorClass,omitempty"`
	ResultHash           string                               `json:"resultHash,omitempty"`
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

type qualityOverviewResponse struct {
	GeneratedAt    time.Time                       `json:"generatedAt"`
	R10            r10QualitySummaryResponse       `json:"r10"`
	R10CoverageOps r10CoverageOpsSummaryResponse   `json:"r10CoverageOps"`
	RRF            rrfQualitySummaryResponse       `json:"rrf"`
	Sovol          sovolQualitySummaryResponse     `json:"sovol"`
	RealAgent      realAgentQualitySummaryResponse `json:"realAgent"`
	Portfolio      portfolioQualitySummaryResponse `json:"portfolio"`
}

type knowledgeRuntimeResponse struct {
	SnapshotStatus   string `json:"snapshotStatus"`
	ActiveSnapshot   string `json:"activeSnapshot,omitempty"`
	RetrievalMode    string `json:"retrievalMode"`
	EmbeddingVersion string `json:"embeddingVersion,omitempty"`
}

type capabilityReleaseOverviewResponse struct {
	KnowledgeRuntime knowledgeRuntimeResponse              `json:"knowledgeRuntime"`
	GeneratedAt      time.Time                             `json:"generatedAt"`
	Release          capabilityReleaseSummaryResponse      `json:"release"`
	Evaluation       capabilityReleaseEvaluationResponse   `json:"evaluation"`
	Capabilities     []capabilityReleaseCapabilityResponse `json:"capabilities"`
}

type capabilityReleaseSummaryResponse struct {
	ReleaseID           string     `json:"releaseId"`
	Status              string     `json:"status"`
	ManifestID          string     `json:"manifestId"`
	DatasetVersion      string     `json:"datasetVersion"`
	ManifestContentHash string     `json:"manifestContentHash"`
	CaseSetHash         string     `json:"caseSetHash"`
	SourceSnapshot      string     `json:"sourceSnapshot"`
	ReviewSnapshot      string     `json:"reviewSnapshot"`
	EmbeddingSnapshot   string     `json:"embeddingSnapshot"`
	RuntimeVersion      string     `json:"runtimeVersion"`
	ModelVersion        string     `json:"modelVersion"`
	PromptVersion       string     `json:"promptVersion"`
	ToolRegistryVersion string     `json:"toolRegistryVersion"`
	ApprovedAt          *time.Time `json:"approvedAt"`
	RevocationReason    string     `json:"revocationReason,omitempty"`
}

type capabilityReleaseEvaluationResponse struct {
	SchemaVersion        string  `json:"schemaVersion"`
	DatasetVersion       string  `json:"datasetVersion"`
	CaseSetHash          string  `json:"caseSetHash"`
	CaseCount            int     `json:"caseCount"`
	PassedCount          int     `json:"passedCount"`
	StatusAccuracy       float64 `json:"statusAccuracy"`
	BoundaryCaseAccuracy float64 `json:"boundaryCaseAccuracy"`
}

type capabilityReleaseCapabilityResponse struct {
	CapabilityID      string                              `json:"capabilityId"`
	Status            string                              `json:"status"`
	Intent            string                              `json:"intent"`
	Brand             string                              `json:"brand"`
	Model             string                              `json:"model"`
	FirmwareFamily    string                              `json:"firmwareFamily"`
	KnowledgeLayer    string                              `json:"knowledgeLayer"`
	RiskLevel         string                              `json:"riskLevel"`
	EvaluationCaseIDs []string                            `json:"evaluationCaseIds"`
	HandoffPolicy     string                              `json:"handoffPolicy"`
	Evidence          []capabilityReleaseEvidenceResponse `json:"evidence"`
}

type capabilityReleaseEvidenceResponse struct {
	SourceID     string `json:"sourceId"`
	Revision     string `json:"revision"`
	CaseID       string `json:"caseId"`
	ChunkID      string `json:"chunkId"`
	ChunkSHA256  string `json:"chunkSha256"`
	SourceSHA256 string `json:"sourceSha256,omitempty"`
}

type workOrderRepairStatusBucketResponse struct {
	Status string `json:"status"`
	Count  int    `json:"count"`
}

type workOrderRepairSummaryResponse struct {
	TotalCount     int                                   `json:"totalCount"`
	ActiveCount    int                                   `json:"activeCount"`
	ResolvedCount  int                                   `json:"resolvedCount"`
	ReopenedCount  int                                   `json:"reopenedCount"`
	PartsUsedCount int                                   `json:"partsUsedCount"`
	Observational  bool                                  `json:"observational"`
	Buckets        []workOrderRepairStatusBucketResponse `json:"buckets"`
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

type portfolioQualitySummaryResponse struct {
	Availability               application.QualityReportAvailability `json:"availability"`
	RunID                      string                                `json:"runId,omitempty"`
	DatasetVersion             string                                `json:"datasetVersion,omitempty"`
	Mode                       string                                `json:"mode,omitempty"`
	Runtime                    string                                `json:"runtime,omitempty"`
	Status                     string                                `json:"status,omitempty"`
	CaseCount                  *int                                  `json:"caseCount,omitempty"`
	RequestCount               *int                                  `json:"requestCount,omitempty"`
	PassedCount                *int                                  `json:"passedCount,omitempty"`
	CapabilityDecisionAccuracy *float64                              `json:"capabilityDecisionAccuracy,omitempty"`
	MultiTurnCompletionRate    *float64                              `json:"multiTurnCompletionRate,omitempty"`
	BoundaryHandoffAccuracy    *float64                              `json:"boundaryHandoffAccuracy,omitempty"`
	CitationBindingRate        *float64                              `json:"citationBindingRate,omitempty"`
	BoundaryAgentCalls         *int                                  `json:"boundaryAgentCalls,omitempty"`
	P50LatencyMS               *float64                              `json:"p50LatencyMs,omitempty"`
	P95LatencyMS               *float64                              `json:"p95LatencyMs,omitempty"`
	AverageToolCalls           *float64                              `json:"averageToolCalls,omitempty"`
	AverageInputTokens         *float64                              `json:"averageInputTokens,omitempty"`
	AverageOutputTokens        *float64                              `json:"averageOutputTokens,omitempty"`
	EstimatedCostUSD           *float64                              `json:"estimatedCostUsd,omitempty"`
	ReleaseID                  string                                `json:"releaseId,omitempty"`
	ManifestID                 string                                `json:"manifestId,omitempty"`
	SourceSnapshot             string                                `json:"sourceSnapshot,omitempty"`
	ToolRegistryVersion        string                                `json:"toolRegistryVersion,omitempty"`
	ReportHash                 string                                `json:"reportHash,omitempty"`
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

func diagnosticAttachmentResponseFromDomain(value attachment.Attachment) diagnosticAttachmentResponse {
	return diagnosticAttachmentResponse{ID: value.ID, SessionID: value.SessionID, WorkOrderID: value.WorkOrderID, FileName: value.FileName, MediaType: value.MediaType, SizeBytes: value.SizeBytes, SHA256: value.SHA256, Status: string(value.Status), TaskID: value.TaskID, FailureReason: value.FailureReason, CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt, ProcessedAt: value.ProcessedAt}
}

func adminTaskResponseFromApplication(value application.TaskRecord) adminTaskResponse {
	return adminTaskResponse{ID: value.ID, Kind: value.Kind, State: value.State, Attempt: value.Attempt, MaxAttempts: value.MaxAttempts, CreatedAt: value.CreatedAt, ScheduledAt: value.ScheduledAt, AttemptedAt: value.AttemptedAt, FinalizedAt: value.FinalizedAt, ErrorClass: value.ErrorClass, Retryable: value.Retryable}
}

func workOrderDraftResponseFromDomain(value diagnosis.WorkOrderDraft) *workOrderDraftResponse {
	value.OneTimeConfirmationToken = ""
	return &workOrderDraftResponse{DraftID: value.DraftID, DraftHash: value.DraftHash, DeviceID: value.DeviceID, Description: value.Description, SuggestedPriority: value.SuggestedPriority, ConfirmationRequired: value.ConfirmationRequired}
}

func diagnosticMessageResponseFromApplication(value application.DiagnosticMessageRecord, role identity.Role) diagnosticMessageResponse {
	result := diagnosticResultResponseFromDomain(application.RedactDiagnosticResult(value.Result), role)
	response := diagnosticMessageResponse{ID: value.ID, SessionID: value.SessionID, ActorID: value.ActorID, Sequence: value.Sequence, Content: value.Content, Result: &result, CreatedAt: value.CreatedAt}
	if value.Outcome != nil {
		feedback := diagnosticOutcomeFeedbackResponseFromDomain(*value.Outcome)
		response.Outcome = &feedback
	}
	return response
}

func diagnosticResultResponseFromDomain(value diagnosis.Result, role identity.Role) diagnosticResultResponse {
	var messageID *uuid.UUID
	if value.MessageID != uuid.Nil {
		copy := value.MessageID
		messageID = &copy
	}
	result := diagnosticResultResponse{MessageID: messageID, SchemaVersion: "agent.result.v1", Summary: value.Summary, Evidence: value.Evidence, Steps: value.Steps, UserSteps: value.UserSteps, ProfessionalSteps: value.ProfessionalSteps, Risks: value.Risks, MissingInformation: value.MissingInformation, ConfirmedInformation: value.ConfirmedInformation, NextQuestions: value.NextQuestions, Uncertainty: value.Uncertainty, ShouldEscalate: value.ShouldEscalate, HandoffReason: value.HandoffReason, ToolSummaries: value.ToolSummaries, ErrorClass: value.ErrorClass, ResultHash: value.ResultHash}
	if value.Retrieval != nil {
		result.Retrieval = &diagnosticRetrievalResponse{Mode: value.Retrieval.Mode}
		if value.Retrieval.Mode == knowledge.RetrievalTextFallback {
			result.Retrieval.Reason = "语义检索暂时不可用，本轮已使用文本检索。"
			if role == identity.RoleSupportAgent || role == identity.RoleAdmin {
				result.Retrieval.FallbackReasons = value.Retrieval.FallbackReasons
			}
		}
	}
	if value.Capability != nil {
		capability := value.Capability
		result.Capability = &diagnosticCapabilitySummaryResponse{SchemaVersion: capability.SchemaVersion, ManifestID: capability.ManifestID, CapabilityID: capability.CapabilityID, Status: string(capability.Status), Intent: capability.Intent, Reason: capability.Reason, NextQuestions: append([]string(nil), capability.NextQuestions...)}
		if capability.Scope != nil {
			scope := capability.Scope
			result.Capability.Scope = &diagnosticCapabilityScopeResponse{Category: scope.Category, Brand: scope.Brand, Model: scope.Model, FirmwareFamily: scope.FirmwareFamily, KnowledgeLayer: scope.KnowledgeLayer}
		}
	}
	if value.EvidenceAssessment != nil {
		assessment := value.EvidenceAssessment
		result.EvidenceAssessment = &evidenceAssessmentResponse{SchemaVersion: assessment.SchemaVersion, Status: assessment.Status, CapabilityID: assessment.CapabilityID, CitationCount: assessment.CitationCount, RequiredCitationCount: assessment.RequiredCitationCount, Reason: assessment.Reason}
	}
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

func diagnosticOutcomeFeedbackResponseFromDomain(value diagnosis.OutcomeFeedback) diagnosticOutcomeFeedbackResponse {
	return diagnosticOutcomeFeedbackResponse{MessageID: value.MessageID, ResultHash: value.ResultHash, Outcome: value.Outcome}
}

func diagnosticOutcomeSummaryResponseFromApplication(value application.DiagnosticOutcomeSummary) diagnosticOutcomeSummaryResponse {
	response := diagnosticOutcomeSummaryResponse{TotalCount: value.TotalCount, ResolvedCount: value.ResolvedCount, StillInvestigatingCount: value.StillInvestigatingCount, NeedsHandoffCount: value.NeedsHandoffCount, ReviewCandidateCount: value.ReviewCandidateCount, Observational: value.Observational, Buckets: make([]diagnosticOutcomeBucketResponse, 0, len(value.Buckets))}
	for _, bucket := range value.Buckets {
		response.Buckets = append(response.Buckets, diagnosticOutcomeBucketResponse{ManifestID: bucket.ManifestID, CapabilityID: bucket.CapabilityID, CapabilityStatus: bucket.CapabilityStatus, EvidenceStatus: bucket.EvidenceStatus, Outcome: bucket.Outcome, Count: bucket.Count})
	}
	return response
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

func qualityOverviewResponseFromApplication(value application.QualityOverview) qualityOverviewResponse {
	response := qualityOverviewResponse{GeneratedAt: value.GeneratedAt, R10: r10QualitySummaryResponse{Availability: value.R10.Availability}, R10CoverageOps: r10CoverageOpsSummaryResponse{Availability: value.R10CoverageOps.Availability}, RRF: rrfQualitySummaryResponse{Availability: value.RRF.Availability}, Sovol: sovolQualitySummaryResponse{Availability: value.Sovol.Availability}, RealAgent: realAgentQualitySummaryResponse{Availability: value.RealAgent.Availability}, Portfolio: portfolioQualitySummaryResponse{Availability: value.Portfolio.Availability}}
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
	if value.Portfolio.Availability == application.QualityReportAvailable {
		response.Portfolio.RunID = value.Portfolio.RunID
		response.Portfolio.DatasetVersion = value.Portfolio.DatasetVersion
		response.Portfolio.Mode = value.Portfolio.Mode
		response.Portfolio.Runtime = value.Portfolio.Runtime
		response.Portfolio.Status = value.Portfolio.Status
		response.Portfolio.CaseCount = qualityInt(value.Portfolio.CaseCount)
		response.Portfolio.RequestCount = qualityInt(value.Portfolio.RequestCount)
		response.Portfolio.PassedCount = qualityInt(value.Portfolio.PassedCount)
		response.Portfolio.CapabilityDecisionAccuracy = qualityFloat(value.Portfolio.CapabilityDecisionAccuracy)
		response.Portfolio.MultiTurnCompletionRate = qualityFloat(value.Portfolio.MultiTurnCompletionRate)
		response.Portfolio.BoundaryHandoffAccuracy = qualityFloat(value.Portfolio.BoundaryHandoffAccuracy)
		response.Portfolio.CitationBindingRate = qualityFloat(value.Portfolio.CitationBindingRate)
		response.Portfolio.BoundaryAgentCalls = qualityInt(value.Portfolio.BoundaryAgentCalls)
		response.Portfolio.P50LatencyMS = qualityFloat(value.Portfolio.P50LatencyMS)
		response.Portfolio.P95LatencyMS = qualityFloat(value.Portfolio.P95LatencyMS)
		response.Portfolio.AverageToolCalls = qualityFloat(value.Portfolio.AverageToolCalls)
		response.Portfolio.AverageInputTokens = qualityFloat(value.Portfolio.AverageInputTokens)
		response.Portfolio.AverageOutputTokens = qualityFloat(value.Portfolio.AverageOutputTokens)
		response.Portfolio.EstimatedCostUSD = qualityFloat(value.Portfolio.EstimatedCostUSD)
		response.Portfolio.ReleaseID = value.Portfolio.ReleaseID
		response.Portfolio.ManifestID = value.Portfolio.ManifestID
		response.Portfolio.SourceSnapshot = value.Portfolio.SourceSnapshot
		response.Portfolio.ToolRegistryVersion = value.Portfolio.ToolRegistryVersion
		response.Portfolio.ReportHash = value.Portfolio.ReportSHA256
	}
	return response
}

func capabilityReleaseOverviewResponseFromApplication(value application.CapabilityReleaseProvenance) capabilityReleaseOverviewResponse {
	response := capabilityReleaseOverviewResponse{
		KnowledgeRuntime: knowledgeRuntimeResponse{
			SnapshotStatus: value.KnowledgeRuntime.SnapshotStatus, ActiveSnapshot: value.KnowledgeRuntime.ActiveSnapshot,
			RetrievalMode: value.KnowledgeRuntime.RetrievalMode, EmbeddingVersion: value.KnowledgeRuntime.EmbeddingVersion,
		},
		GeneratedAt: value.GeneratedAt,
		Release: capabilityReleaseSummaryResponse{
			ReleaseID: value.Release.ReleaseID, Status: value.Release.Status, ManifestID: value.Release.ManifestID,
			DatasetVersion: value.Release.DatasetVersion, ManifestContentHash: value.Release.ManifestContentHash,
			CaseSetHash: value.Release.CaseSetHash, SourceSnapshot: value.Release.SourceSnapshot,
			ReviewSnapshot: value.Release.ReviewSnapshot, EmbeddingSnapshot: value.Release.EmbeddingSnapshot,
			RuntimeVersion: value.Release.RuntimeVersion, ModelVersion: value.Release.ModelVersion,
			PromptVersion: value.Release.PromptVersion, ToolRegistryVersion: value.Release.ToolRegistryVersion,
			ApprovedAt: value.Release.ApprovedAt, RevocationReason: value.Release.RevocationReason,
		},
		Evaluation: capabilityReleaseEvaluationResponse{
			SchemaVersion: value.Evaluation.SchemaVersion, DatasetVersion: value.Evaluation.DatasetVersion,
			CaseSetHash: value.Evaluation.CaseSetHash, CaseCount: value.Evaluation.CaseCount,
			PassedCount: value.Evaluation.PassedCount, StatusAccuracy: value.Evaluation.StatusAccuracy,
			BoundaryCaseAccuracy: value.Evaluation.BoundaryCaseAccuracy,
		},
		Capabilities: make([]capabilityReleaseCapabilityResponse, 0, len(value.Capabilities)),
	}
	for _, item := range value.Capabilities {
		capabilityValue := capabilityReleaseCapabilityResponse{
			CapabilityID: item.CapabilityID, Status: string(item.Status), Intent: item.Intent, Brand: item.Brand,
			Model: item.Model, FirmwareFamily: item.FirmwareFamily, KnowledgeLayer: item.KnowledgeLayer,
			RiskLevel: item.RiskLevel, EvaluationCaseIDs: append([]string(nil), item.EvaluationCaseIDs...),
			HandoffPolicy: item.HandoffPolicy, Evidence: make([]capabilityReleaseEvidenceResponse, 0, len(item.Evidence)),
		}
		for _, evidence := range item.Evidence {
			capabilityValue.Evidence = append(capabilityValue.Evidence, capabilityReleaseEvidenceResponse{SourceID: evidence.SourceID, Revision: evidence.Revision, CaseID: evidence.CaseID, ChunkID: evidence.ChunkID, ChunkSHA256: evidence.ChunkSHA256, SourceSHA256: evidence.SourceSHA256})
		}
		response.Capabilities = append(response.Capabilities, capabilityValue)
	}
	return response
}

func workOrderRepairSummaryResponseFromApplication(value application.WorkOrderRepairSummary) workOrderRepairSummaryResponse {
	response := workOrderRepairSummaryResponse{TotalCount: value.TotalCount, ActiveCount: value.ActiveCount, ResolvedCount: value.ResolvedCount, ReopenedCount: value.ReopenedCount, PartsUsedCount: value.PartsUsedCount, Observational: value.Observational, Buckets: make([]workOrderRepairStatusBucketResponse, 0, len(value.Buckets))}
	for _, bucket := range value.Buckets {
		response.Buckets = append(response.Buckets, workOrderRepairStatusBucketResponse{Status: string(bucket.Status), Count: bucket.Count})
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

func pointerString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

type pageCursor struct {
	Scope     string    `json:"scope"`
	Sort      string    `json:"sort,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
	Priority  int       `json:"priority,omitempty"`
	ID        uuid.UUID `json:"id"`
}

func encodePageCursor(scope string, createdAt time.Time, id uuid.UUID) string {
	raw, _ := json.Marshal(pageCursor{Scope: scope, CreatedAt: createdAt.UTC(), ID: id})
	return base64.RawURLEncoding.EncodeToString(raw)
}

func encodeWorkOrderCursor(value application.WorkOrderCursor) string {
	sortMode := value.Sort
	if sortMode == "" {
		sortMode = application.WorkOrderSortRecent
	}
	raw, _ := json.Marshal(pageCursor{Scope: "work_orders", Sort: string(sortMode), CreatedAt: value.CreatedAt.UTC(), UpdatedAt: value.UpdatedAt.UTC(), Priority: value.PriorityRank, ID: value.ID})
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

func decodeWorkOrderCursor(raw string, sortMode application.WorkOrderSort) (*application.WorkOrderCursor, error) {
	cursor, err := decodePageCursor(raw, "work_orders")
	if err != nil || cursor == nil {
		return nil, err
	}
	if sortMode == "" {
		sortMode = application.WorkOrderSortRecent
	}
	encodedSort := application.WorkOrderSort(cursor.Sort)
	if encodedSort == "" {
		encodedSort = application.WorkOrderSortRecent
	}
	if encodedSort != sortMode {
		return nil, domain.ErrValidation
	}
	if encodedSort == application.WorkOrderSortPriority && (cursor.UpdatedAt.IsZero() || cursor.Priority < 1 || cursor.Priority > 4) {
		return nil, domain.ErrValidation
	}
	return &application.WorkOrderCursor{Sort: encodedSort, CreatedAt: cursor.CreatedAt, UpdatedAt: cursor.UpdatedAt, PriorityRank: cursor.Priority, ID: cursor.ID}, nil
}
