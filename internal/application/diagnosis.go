package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/capability"
	"github.com/2116657276/DevicePilot/internal/domain/device"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/workorder"
)

type CreateDeviceCommand struct {
	Actor        identity.User
	Brand        string
	Model        string
	SerialNumber string
	PurchaseDate string
	Notes        string
}

func (s *Service) CreateDevice(ctx context.Context, command CreateDeviceCommand) (device.Device, error) {
	value, err := device.New(s.ids.New(), command.Actor.ID, command.Brand, command.Model, command.SerialNumber, command.PurchaseDate, command.Notes, s.clock.Now())
	if err != nil {
		return device.Device{}, err
	}
	// Model registration is additive: a device may still be recorded when a
	// user enters an unknown or ambiguous model, but an exact catalog match is
	// persisted so later retrieval can use normalized scope IDs.
	if catalogStore, ok := s.deviceStore.(ProductModelCatalog); ok {
		resolution, resolveErr := ResolveModel(ctx, catalogStore, value.Brand, value.Model, false)
		if resolveErr == nil && resolution.Status == ModelResolutionResolved && len(resolution.Candidates) == 1 {
			value.ProductModelID = &resolution.Candidates[0].ID
		}
	}
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "device", value.ID, "create", s.clock.Now())
	if err := s.deviceStore.CreateDevice(ctx, value, entry); err != nil {
		return device.Device{}, err
	}
	return value, nil
}

func (s *Service) ListDevices(ctx context.Context, actor identity.User) ([]device.Device, error) {
	return s.deviceStore.ListDevices(ctx, actor)
}

func (s *Service) ListDevicesPage(ctx context.Context, actor identity.User, query DeviceListQuery) (DeviceList, error) {
	limit, err := normalizePageSize(query.Limit)
	if err != nil {
		return DeviceList{}, err
	}
	query.Limit = limit
	return s.deviceStore.ListDevicesPage(ctx, actor, query)
}

// ListDeviceDiagnosticCapabilities first resolves device visibility through
// the store, then returns the safe capability catalogue for that exact device.
func (s *Service) ListDeviceDiagnosticCapabilities(ctx context.Context, actor identity.User, deviceID uuid.UUID) ([]DeviceDiagnosticCapability, error) {
	value, err := s.deviceStore.GetDevice(ctx, actor, deviceID)
	if err != nil {
		return nil, err
	}
	if s.capabilityManifest == nil {
		return []DeviceDiagnosticCapability{}, nil
	}
	return ListDeviceDiagnosticCapabilities(*s.capabilityManifest, value), nil
}

type CreateDiagnosticSessionCommand struct {
	Actor    identity.User
	DeviceID uuid.UUID
}

func (s *Service) CreateDiagnosticSession(ctx context.Context, command CreateDiagnosticSessionCommand) (diagnosis.Session, error) {
	if _, err := s.deviceStore.GetDevice(ctx, command.Actor, command.DeviceID); err != nil {
		return diagnosis.Session{}, err
	}
	now := s.clock.Now().UTC()
	session := diagnosis.NewSession(s.ids.New(), command.DeviceID, command.Actor.ID, now)
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "diagnostic_session", session.ID, "create", now)
	if err := s.diagnosisStore.CreateDiagnosticSession(ctx, session, entry); err != nil {
		return diagnosis.Session{}, err
	}
	return session, nil
}

func (s *Service) GetDiagnosticSession(ctx context.Context, actor identity.User, id uuid.UUID) (diagnosis.Session, error) {
	return s.diagnosisStore.GetDiagnosticSession(ctx, actor, id)
}

func (s *Service) GetDiagnosticSessionHistory(ctx context.Context, actor identity.User, id uuid.UUID, after, limit int64) (DiagnosticSessionHistory, error) {
	if id == uuid.Nil || after < 0 || limit < 1 || limit > 100 {
		return DiagnosticSessionHistory{}, domain.ErrValidation
	}
	history, err := s.diagnosisStore.GetDiagnosticSessionHistory(ctx, actor, id, after, limit)
	if err != nil {
		return DiagnosticSessionHistory{}, err
	}
	for index := range history.Messages {
		history.Messages[index].Result = RedactDiagnosticResult(history.Messages[index].Result)
	}
	if history.CurrentDraft != nil {
		// The immutable message records the original proposal. Read the
		// current work order before advertising it as pending confirmation.
		order, err := s.workOrderStore.GetWorkOrder(ctx, actor, history.CurrentDraft.DraftID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return DiagnosticSessionHistory{}, err
		}
		if err != nil || order.Status != workorder.StatusDraft {
			history.CurrentDraft = nil
		} else {
			draft := *history.CurrentDraft
			draft.OneTimeConfirmationToken = ""
			history.CurrentDraft = &draft
		}
	}
	return history, nil
}

// RedactDiagnosticResult keeps history and replay responses safe even when a
// store implementation returns a result loaded directly from persistence.
func RedactDiagnosticResult(value diagnosis.Result) diagnosis.Result {
	result := value
	result.Evidence = append([]string(nil), value.Evidence...)
	result.Steps = append([]string(nil), value.Steps...)
	result.UserSteps = append([]string(nil), value.UserSteps...)
	result.ProfessionalSteps = append([]string(nil), value.ProfessionalSteps...)
	result.Risks = append([]string(nil), value.Risks...)
	result.MissingInformation = append([]string(nil), value.MissingInformation...)
	result.ConfirmedInformation = append([]string(nil), value.ConfirmedInformation...)
	result.NextQuestions = append([]string(nil), value.NextQuestions...)
	result.Uncertainty = append([]string(nil), value.Uncertainty...)
	result.Citations = append([]diagnosis.Citation(nil), value.Citations...)
	result.ToolSummaries = append([]diagnosis.ToolSummary(nil), value.ToolSummaries...)
	if value.Capability != nil {
		capability := *value.Capability
		capability.NextQuestions = append([]string(nil), value.Capability.NextQuestions...)
		if value.Capability.Scope != nil {
			scope := *value.Capability.Scope
			capability.Scope = &scope
		}
		result.Capability = &capability
	}
	if value.EvidenceAssessment != nil {
		assessment := *value.EvidenceAssessment
		result.EvidenceAssessment = &assessment
	}
	if value.WorkOrderDraft != nil {
		draft := *value.WorkOrderDraft
		draft.OneTimeConfirmationToken = ""
		result.WorkOrderDraft = &draft
	}
	return result
}

type SendDiagnosticMessageCommand struct {
	Actor          identity.User
	SessionID      uuid.UUID
	Content        string
	AttachmentIDs  []uuid.UUID
	IdempotencyKey string
	SessionToken   string
}

func (s *Service) SendDiagnosticMessage(ctx context.Context, command SendDiagnosticMessageCommand) (diagnosis.Result, error) {
	content := strings.TrimSpace(command.Content)
	if content == "" || len([]rune(content)) > 6000 || len(strings.TrimSpace(command.IdempotencyKey)) < 16 || len(command.IdempotencyKey) > 128 {
		return diagnosis.Result{}, domain.ErrValidation
	}
	executionStarted := time.Now()
	session, err := s.diagnosisStore.GetDiagnosticSession(ctx, command.Actor, command.SessionID)
	if err != nil {
		return diagnosis.Result{}, err
	}
	if len(command.AttachmentIDs) > 0 {
		if s.attachments == nil {
			return diagnosis.Result{}, domain.ErrDependency
		}
		if len(command.AttachmentIDs) > 5 {
			return diagnosis.Result{}, domain.ErrValidation
		}
		seenAttachments := make(map[uuid.UUID]struct{}, len(command.AttachmentIDs))
		for _, attachmentID := range command.AttachmentIDs {
			if attachmentID == uuid.Nil {
				return diagnosis.Result{}, domain.ErrValidation
			}
			if _, exists := seenAttachments[attachmentID]; exists {
				return diagnosis.Result{}, domain.ErrValidation
			}
			seenAttachments[attachmentID] = struct{}{}
		}
		if err := s.attachments.ValidateDiagnosticAttachments(ctx, command.Actor, session.ID, command.AttachmentIDs); err != nil {
			return diagnosis.Result{}, err
		}
	}
	dev, err := s.deviceStore.GetDevice(ctx, command.Actor, session.DeviceID)
	if err != nil {
		return diagnosis.Result{}, err
	}
	now := s.clock.Now().UTC()
	requestHash := hashValue(struct {
		SessionID     uuid.UUID   `json:"sessionId"`
		Content       string      `json:"content"`
		AttachmentIDs []uuid.UUID `json:"attachmentIds"`
	}{session.ID, content, append([]uuid.UUID(nil), command.AttachmentIDs...)})
	key := strings.TrimSpace(command.IdempotencyKey)
	claim, err := s.diagnosisStore.ClaimDiagnostic(ctx, command.Actor, key, requestHash, s.clock)
	if err != nil {
		return diagnosis.Result{}, err
	}
	if claim.Replay != nil {
		return *claim.Replay, nil
	}
	if claim.Token == uuid.Nil {
		return diagnosis.Result{}, domain.ErrConflict
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = s.diagnosisStore.ReleaseDiagnosticClaim(cleanupCtx, command.Actor, key, requestHash, claim.Token)
	}()
	conversationContext := s.loadCapabilityDecisionContext(ctx, command.Actor, session.ID)
	runID := s.ids.New()
	messageID := s.ids.New()
	startedAt := now
	var capabilityResolution *CapabilityResolution
	var evidencePolicy *EvidencePolicy
	safetyResult, immediateHandoff := immediateDeviceSafetyHandoff(content)
	if immediateHandoff && s.capabilityManifest != nil {
		resolved := resolution(s.capabilityManifest.ManifestID, capability.StatusBoundary, safetyResult.Summary, nil, nil)
		capabilityResolution = &resolved
	} else if s.capabilityManifest != nil {
		resolved := ResolveCapabilityWithContext(*s.capabilityManifest, dev, CapabilityDecisionContext{Question: content, Turn: conversationContext.Turn, ConfirmedFacts: conversationContext.ConfirmedFacts, ConfirmedIntent: conversationContext.ConfirmedIntent, ConfirmedFirmwareFamily: conversationContext.ConfirmedFirmwareFamily})
		capabilityResolution = &resolved
		if resolved.Summary.Status == capability.StatusSupported && resolved.Capability != nil {
			conversationContext.CapabilityID = resolved.Summary.CapabilityID
			conversationContext.CapabilityStatus = capability.StatusSupported
			conversationContext.ConfirmedIntent = resolved.Summary.Intent
			if scope := resolved.Summary.Scope; scope != nil && scope.FirmwareFamily != "" {
				conversationContext.ConfirmedFirmwareFamily = scope.FirmwareFamily
			}
			conversationContext.OutstandingQuestions = nil
			policy := buildEvidencePolicy(*s.capabilityManifest, resolved)
			evidencePolicy = &policy
		}
	}
	capabilityGateDuration := time.Since(executionStarted)
	// The externally observed diagnostic budget is 30 seconds. Give Pi 29
	// seconds and reserve the final second for HTTP decoding, Go safety/citation
	// gates and atomic persistence instead of letting model time consume the
	// entire request budget.
	var agentResult AgentResult
	var agentErr error
	var runtimeDuration time.Duration
	if immediateHandoff {
		agentResult = AgentResult{Result: safetyResult, Provider: "device-safety", Model: "rules", Runtime: "go", SchemaVersion: "agent.result.v2", Route: "handoff", OrchestrationVersion: "capability-gate.v1", SafetyPolicyVersion: "device-safety.v1"}
	} else if capabilityResolution != nil && capabilityResolution.Summary.Status != capability.StatusSupported {
		gateRoute := "single"
		if capabilityResolution.Summary.Status == capability.StatusBoundary {
			gateRoute = "handoff"
		}
		agentResult = AgentResult{Result: capabilityGateResult(*capabilityResolution), Provider: "capability-gate", Model: "manifest", Runtime: "go", SchemaVersion: "agent.result.v2", Route: gateRoute, OrchestrationVersion: "capability-gate.v1", SafetyPolicyVersion: "device-safety.v1"}
	} else {
		agentContext, cancelAgent := context.WithTimeout(ctx, 30*time.Second)
		defer cancelAgent()
		runtimeStarted := time.Now()
		agentResult, agentErr = s.agent.Run(agentContext, AgentRunRequest{RunID: runID, Actor: command.Actor, Session: session, Device: dev, Question: content, Context: conversationContext, Evidence: evidencePolicy, Deadline: now.Add(29 * time.Second), SessionToken: command.SessionToken})
		runtimeDuration = time.Since(runtimeStarted)
		if agentErr != nil {
			runtime, schemaVersion, orchestrationVersion := "pi", "agent.result.v2", "pi-single.v2"
			if reporter, ok := s.agent.(AgentRuntimeReporter); ok {
				runtime, schemaVersion, orchestrationVersion = reporter.RuntimeMetadata()
			}
			agentResult = AgentResult{Retrieval: agentResult.Retrieval, Result: humanHandoffResult(agentErr), Provider: "unavailable", Model: "unavailable", Runtime: runtime, SchemaVersion: schemaVersion, Route: "handoff", OrchestrationVersion: orchestrationVersion, SafetyPolicyVersion: "device-safety.v1"}
		}
	}
	validationStarted := time.Now()
	result := agentResult.Result
	if len(result.NextQuestions) == 0 {
		result.NextQuestions = append([]string(nil), result.MissingInformation...)
	}
	// Draft identity, hash and confirmation token are always issued by Go. Any
	// model-provided values are discarded before the result is persisted.
	result.WorkOrderDraft = nil
	if err := result.Validate(); err != nil {
		result = humanHandoffResult(fmt.Errorf("invalid agent result: %w", err))
	}
	assessment := assessEvidence(capabilityResolution, result.Citations)
	if evidencePolicy != nil && assessment != nil {
		assessment.RequiredCitationCount = evidencePolicy.RequiredCitationCount
	}
	if len(result.Citations) == 0 && !result.ShouldEscalate && !allowsClarificationWithoutCitation(capabilityResolution) {
		result = humanHandoffResult(errors.New("agent result has no evidence"))
		result.HandoffReason = "evidence_missing"
		assessment = assessEvidence(capabilityResolution, nil)
		if evidencePolicy != nil {
			assessment.RequiredCitationCount = evidencePolicy.RequiredCitationCount
		}
	}
	if len(result.Citations) > 0 {
		if err := s.diagnosisStore.ValidateCitations(ctx, command.Actor, session.DeviceID, result.Citations); err != nil {
			result = humanHandoffResult(fmt.Errorf("citation validation failed: %w", err))
			result.HandoffReason = "citation_validation_failed"
			assessment = assessEvidence(capabilityResolution, nil)
			if evidencePolicy != nil {
				assessment.RequiredCitationCount = evidencePolicy.RequiredCitationCount
			}
		}
	}
	if evidencePolicy != nil && !result.ShouldEscalate {
		if err := validateEvidencePolicy(*evidencePolicy, result.Citations); err != nil {
			result = humanHandoffResult(err)
			result.HandoffReason = "evidence_binding_failed"
			assessment = assessEvidence(capabilityResolution, nil)
			assessment.RequiredCitationCount = evidencePolicy.RequiredCitationCount
			assessment.Reason = "引用未命中已发布能力的 source/revision/chunk/hash 证据范围。"
		}
	}
	if assessment.Status == "conflict" {
		citations := append([]diagnosis.Citation(nil), result.Citations...)
		result = humanHandoffResult(errors.New("evidence conflict"))
		result.Citations = citations
		result.HandoffReason = "evidence_conflict"
		assessment.Reason = "引用存在冲突，已停止自动结论并转人工。"
	}
	if !result.ShouldEscalate && !allowsClarificationWithoutCitation(capabilityResolution) {
		reason, summary := s.reviewDiagnosticRequest(ctx, content, dev)
		if reason != "" {
			toolSummaries := result.ToolSummaries
			result = diagnosis.Result{
				Summary: summary, Steps: []string{"请保留设备当前安全状态，等待人工复核。"},
				ShouldEscalate: true, HandoffReason: reason, ToolSummaries: toolSummaries,
			}
			agentResult.Route = "handoff"
			assessment = assessEvidence(capabilityResolution, nil)
			if evidencePolicy != nil {
				assessment.RequiredCitationCount = evidencePolicy.RequiredCitationCount
			}
			if reason == "evidence_conflict" {
				assessment.Status = "conflict"
				assessment.Reason = summary
			}
		}
	}
	applyCapabilityMetadata(&result, capabilityResolution, assessment)
	var draft *workorder.WorkOrder
	if agentResult.Draft != nil && !result.ShouldEscalate {
		candidate := agentResult.Draft
		if candidate.SuggestedPriority == "" {
			candidate.SuggestedPriority = workorder.PriorityNormal
		}
		if len(result.Citations) == 0 {
			result = humanHandoffResult(errors.New("draft has no evidence"))
		} else {
			plainToken, tokenDigest, issueErr := s.tokens.Issue()
			if issueErr != nil {
				return diagnosis.Result{}, issueErr
			}
			draftID := s.ids.New()
			draftHash := hashValue(struct {
				DraftID     uuid.UUID            `json:"draftId"`
				DeviceID    uuid.UUID            `json:"deviceId"`
				Description string               `json:"description"`
				Priority    workorder.Priority   `json:"priority"`
				Citations   []diagnosis.Citation `json:"citations"`
			}{draftID, session.DeviceID, strings.TrimSpace(candidate.Description), candidate.SuggestedPriority, result.Citations})
			value, draftErr := workorder.NewDraft(draftID, session.DeviceID, command.Actor.ID, candidate.Description, candidate.SuggestedPriority, draftHash, tokenDigest, now.Add(s.draftTTL), now)
			if draftErr != nil {
				result = humanHandoffResult(fmt.Errorf("invalid work order draft: %w", draftErr))
			} else {
				draft = &value
				result.WorkOrderDraft = &diagnosis.WorkOrderDraft{DraftID: draftID, DraftHash: draftHash, DeviceID: session.DeviceID, Description: value.Description, SuggestedPriority: string(value.Priority), ConfirmationRequired: true, OneTimeConfirmationToken: plainToken}
			}
		}
	}
	result.Retrieval = agentResult.Retrieval
	if err := result.Validate(); err != nil {
		return diagnosis.Result{}, err
	}
	if strings.TrimSpace(result.ResultHash) == "" {
		unsigned := result
		unsigned.ResultHash = ""
		result.ResultHash = hashValue(unsigned)
	}
	result.MessageID = messageID
	entry := newAudit(s.ids.New(), "", command.Actor.ID, command.Actor.Role, "diagnostic_session", session.ID, "send_message", now)
	entry.CorrelationID = runID.String()
	status := "succeeded"
	if result.ShouldEscalate {
		status = "handed_off"
	}
	if agentErr != nil {
		status = "safe_degraded"
	}
	provider := strings.TrimSpace(agentResult.Provider)
	if provider == "" {
		provider = "unknown"
	}
	model := strings.TrimSpace(agentResult.Model)
	if model == "" {
		model = "unknown"
	}
	finishedAt := s.clock.Now().UTC()
	record := DiagnosticRecord{
		Actor: command.Actor, MessageID: messageID, SessionID: session.ID, DeviceID: session.DeviceID, Content: content,
		AttachmentIDs:  append([]uuid.UUID(nil), command.AttachmentIDs...),
		IdempotencyKey: key, RequestHash: requestHash, ClaimToken: claim.Token, Result: result, Draft: draft,
		Agent: AgentRunRecord{
			ID: runID, Provider: provider, Model: model, SchemaVersion: valueOrAgentMetadata(agentResult.SchemaVersion, "agent.result.v2"), InputHash: requestHash,
			Status: status, HandoffReason: result.HandoffReason, ErrorClass: result.ErrorClass,
			Runtime: valueOrAgentMetadata(agentResult.Runtime, "pi"), Route: valueOrAgentMetadata(agentResult.Route, map[bool]string{true: "handoff", false: "single"}[result.ShouldEscalate]),
			ModelCalls: agentResult.ModelCalls, ToolCalls: agentResult.ToolCalls, InputTokens: agentResult.InputTokens, OutputTokens: agentResult.OutputTokens,
			ToolTurns: agentResult.ToolTurns, CachedToolCalls: agentResult.CachedToolCalls, DeferredToolCalls: agentResult.DeferredToolCalls, CancellationReason: agentResult.CancellationReason,
			EstimatedCostUSD: agentResult.EstimatedCostUSD, OrchestrationVersion: valueOrAgentMetadata(agentResult.OrchestrationVersion, "pi-single.v2"), SafetyPolicyVersion: valueOrAgentMetadata(agentResult.SafetyPolicyVersion, "device-safety.v1"),
			StartedAt: startedAt, FinishedAt: finishedAt, CreatedAt: now,
		},
		CreatedAt: now, Audit: entry,
	}
	persistenceStarted := time.Now()
	persisted, recordErr := s.diagnosisStore.RecordDiagnostic(ctx, record, s.clock)
	observation := AgentRunObservation{
		Provider:               provider,
		Outcome:                status,
		HandoffReason:          result.HandoffReason,
		CapabilityGateDuration: capabilityGateDuration,
		RuntimeDuration:        runtimeDuration,
		ValidationDuration:     time.Since(validationStarted),
		PersistenceDuration:    time.Since(persistenceStarted),
		TotalDuration:          time.Since(executionStarted),
		CachedToolCalls:        agentResult.CachedToolCalls,
		Tools:                  agentToolObservations(result.ToolSummaries),
	}
	if recordErr != nil {
		observation.Outcome = "persistence_failed"
		s.observeAgentRun(observation)
		return diagnosis.Result{}, recordErr
	}
	s.observeAgentRun(observation)
	return persisted, nil
}

func agentToolObservations(summaries []diagnosis.ToolSummary) []AgentToolObservation {
	if len(summaries) == 0 {
		return nil
	}
	observations := make([]AgentToolObservation, 0, len(summaries))
	for _, summary := range summaries {
		duration := time.Duration(summary.DurationMS) * time.Millisecond
		if duration < 0 {
			duration = 0
		}
		observations = append(observations, AgentToolObservation{ToolName: summary.ToolName, Outcome: summary.Status, Duration: duration})
	}
	return observations
}

func (s *Service) SubmitDiagnosticOutcome(ctx context.Context, actor identity.User, messageID uuid.UUID, outcome diagnosis.Outcome) (diagnosis.OutcomeFeedback, error) {
	if messageID == uuid.Nil || outcome.Validate() != nil {
		return diagnosis.OutcomeFeedback{}, domain.ErrValidation
	}
	now := s.clock.Now().UTC()
	entry := newAudit(s.ids.New(), "", actor.ID, actor.Role, "diagnostic_message", messageID, "outcome_update", now)
	return s.diagnosisStore.UpsertDiagnosticOutcome(ctx, actor, messageID, outcome, entry)
}

func (s *Service) GetDiagnosticOutcomeSummary(ctx context.Context, actor identity.User) (DiagnosticOutcomeSummary, error) {
	if actor.Role != identity.RoleAdmin {
		return DiagnosticOutcomeSummary{}, domain.ErrForbidden
	}
	return s.diagnosisStore.GetDiagnosticOutcomeSummary(ctx, actor)
}

func buildEvidencePolicy(manifest capability.Manifest, resolution CapabilityResolution) EvidencePolicy {
	policy := EvidencePolicy{
		CapabilityID:          resolution.Summary.CapabilityID,
		ManifestID:            manifest.ManifestID,
		Brand:                 resolution.Summary.Scope.Brand,
		Model:                 resolution.Summary.Scope.Model,
		FirmwareFamily:        resolution.Summary.Scope.FirmwareFamily,
		KnowledgeLayer:        resolution.Summary.Scope.KnowledgeLayer,
		ScopeMode:             EvidenceScopeModeStrictChunk,
		RequiredCitationCount: 1,
	}
	if resolution.Capability == nil {
		return policy
	}
	scopeRevision := false
	for _, evidence := range resolution.Capability.Evidence {
		if strings.TrimSpace(evidence.ChunkID) == "" {
			scopeRevision = true
		}
		policy.Selectors = append(policy.Selectors, EvidenceSelector{
			SourceID:    evidence.SourceID,
			Revision:    evidence.Revision,
			ChunkID:     evidence.ChunkID,
			ChunkSHA256: evidence.ChunkSHA256,
		})
	}
	if scopeRevision {
		policy.ScopeMode = EvidenceScopeModeScopeRevision
		policy.RequiredCitationCount = 1
	} else {
		policy.RequiredCitationCount = len(resolution.Capability.Evidence)
		if policy.RequiredCitationCount < 1 {
			policy.RequiredCitationCount = 1
		}
	}
	return policy
}

func effectiveEvidenceScopeMode(policy EvidencePolicy) string {
	if strings.EqualFold(strings.TrimSpace(policy.ScopeMode), EvidenceScopeModeScopeRevision) {
		return EvidenceScopeModeScopeRevision
	}
	for _, selector := range policy.Selectors {
		if strings.TrimSpace(selector.ChunkID) == "" {
			return EvidenceScopeModeScopeRevision
		}
	}
	return EvidenceScopeModeStrictChunk
}

func validateEvidencePolicy(policy EvidencePolicy, citations []diagnosis.Citation) error {
	if policy.CapabilityID == "" || policy.ManifestID == "" || len(policy.Selectors) == 0 || len(citations) < policy.RequiredCitationCount {
		return fmt.Errorf("%w: evidence policy is incomplete or citation count is insufficient", domain.ErrConflict)
	}
	mode := effectiveEvidenceScopeMode(policy)
	for _, citation := range citations {
		matched := false
		if mode == EvidenceScopeModeScopeRevision {
			if strings.TrimSpace(citation.ChunkID) == "" || strings.TrimSpace(citation.ContentHash) == "" {
				return fmt.Errorf("%w: citation is missing chunk identity or content hash", domain.ErrConflict)
			}
			layerOK := strings.TrimSpace(policy.KnowledgeLayer) == "" || citation.KnowledgeLayer == policy.KnowledgeLayer
			firmwareOK := strings.TrimSpace(policy.FirmwareFamily) == "" || containsFoldString(citation.FirmwareFamilies, policy.FirmwareFamily)
			if layerOK && firmwareOK {
				for _, selector := range policy.Selectors {
					if citation.SourceID == selector.SourceID && citation.Revision == selector.Revision {
						matched = true
						break
					}
				}
			}
		} else {
			for _, selector := range policy.Selectors {
				if citation.SourceID == selector.SourceID && citation.Revision == selector.Revision && citation.ChunkID == selector.ChunkID && strings.EqualFold(citation.ContentHash, selector.ChunkSHA256) && citation.KnowledgeLayer == policy.KnowledgeLayer && containsFoldString(citation.FirmwareFamilies, policy.FirmwareFamily) {
					matched = true
					break
				}
			}
		}
		if !matched {
			return fmt.Errorf("%w: citation is outside capability evidence policy", domain.ErrConflict)
		}
	}
	return nil
}

func containsFoldString(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(target)) {
			return true
		}
	}
	return false
}

func (s *Service) loadCapabilityDecisionContext(ctx context.Context, actor identity.User, sessionID uuid.UUID) ConversationContext {
	messages, err := s.diagnosisStore.GetRecentDiagnosticMessages(ctx, actor, sessionID, 8)
	if err != nil {
		return ConversationContext{}
	}
	turn := len(messages)
	if len(messages) > 0 && messages[len(messages)-1].Sequence > 0 {
		turn = int(messages[len(messages)-1].Sequence)
	}
	context := ConversationContext{Turn: turn}
	for index := len(messages) - 1; index >= 0; index-- {
		result := messages[index].Result
		if len(context.ConfirmedFacts) < 8 {
			remaining := 8 - len(context.ConfirmedFacts)
			facts := result.ConfirmedInformation
			if len(facts) > remaining {
				facts = facts[:remaining]
			}
			context.ConfirmedFacts = append(context.ConfirmedFacts, facts...)
		}
		if result.Capability == nil {
			continue
		}
		if context.ConfirmedIntent == "" && result.Capability.Status != capability.StatusBoundary {
			context.ConfirmedIntent = result.Capability.Intent
			context.CapabilityID = result.Capability.CapabilityID
			context.CapabilityStatus = result.Capability.Status
		}
		if context.ConfirmedFirmwareFamily == "" && result.Capability.Status == capability.StatusSupported && result.Capability.Scope != nil {
			context.ConfirmedFirmwareFamily = result.Capability.Scope.FirmwareFamily
		}
		if len(context.OutstandingQuestions) == 0 {
			questions := result.NextQuestions
			if len(questions) == 0 {
				questions = result.MissingInformation
			}
			if len(questions) > 4 {
				questions = questions[:4]
			}
			context.OutstandingQuestions = append(context.OutstandingQuestions, questions...)
		}
	}
	return context
}

func valueOrAgentMetadata(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return strings.TrimSpace(value)
}
