package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/workorder"
)

const (
	AgentRequestSchemaVersion = "agent.request.v1"
	AgentResultSchemaVersion  = "agent.result.v1"
	AgentToolRegistryVersion  = "knowledge.read.v1"
	agentRunPath              = "/internal/v1/agent/run"
	defaultAgentTimeout       = 35 * time.Second
	defaultAgentMaxResponse   = 1 << 20
)

type HTTPRunner struct {
	endpoint         string
	sharedSecret     string
	provider         string
	model            string
	client           *http.Client
	timeout          time.Duration
	maxResponseBytes int64
}

type HTTPRunnerOptions struct {
	BaseURL          string
	SharedSecret     string
	Provider         string
	Model            string
	Client           *http.Client
	Timeout          time.Duration
	MaxResponseBytes int64
}

func NewHTTPRunner(options HTTPRunnerOptions) (*HTTPRunner, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(options.BaseURL), "/")
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, fmt.Errorf("%w: invalid AI service URL", domain.ErrValidation)
	}
	if strings.TrimSpace(options.SharedSecret) == "" {
		return nil, fmt.Errorf("%w: internal shared secret is required", domain.ErrValidation)
	}
	if options.Client == nil {
		options.Client = &http.Client{}
	}
	if options.Timeout <= 0 {
		options.Timeout = defaultAgentTimeout
	}
	if options.Timeout > time.Minute {
		return nil, fmt.Errorf("%w: agent timeout is too large", domain.ErrValidation)
	}
	if options.MaxResponseBytes <= 0 {
		options.MaxResponseBytes = defaultAgentMaxResponse
	}
	if options.MaxResponseBytes > 4*1024*1024 {
		return nil, fmt.Errorf("%w: agent response limit is too large", domain.ErrValidation)
	}
	provider := strings.TrimSpace(options.Provider)
	if provider == "" {
		provider = "unknown"
	}
	model := strings.TrimSpace(options.Model)
	if model == "" {
		model = "unknown"
	}
	return &HTTPRunner{endpoint: baseURL + agentRunPath, sharedSecret: options.SharedSecret, provider: provider, model: model, client: options.Client, timeout: options.Timeout, maxResponseBytes: options.MaxResponseBytes}, nil
}

func (r *HTTPRunner) Run(ctx context.Context, request application.AgentRunRequest) (application.AgentResult, error) {
	if r == nil || r.client == nil || strings.TrimSpace(r.endpoint) == "" {
		return application.AgentResult{}, domain.ErrDependency
	}
	if request.RunID == uuid.Nil || request.Session.ID == uuid.Nil || request.Device.ID == uuid.Nil || request.Actor.ID == uuid.Nil || strings.TrimSpace(request.Question) == "" || request.Deadline.IsZero() {
		return application.AgentResult{}, domain.ErrValidation
	}
	if strings.TrimSpace(request.SessionToken) == "" {
		return application.AgentResult{}, domain.ErrUnauthorized
	}
	payload, err := json.Marshal(agentRequestWire{
		SchemaVersion: AgentRequestSchemaVersion,
		AgentRunID:    request.RunID,
		SessionID:     request.Session.ID,
		ActorID:       request.Actor.ID,
		Device: agentDeviceWire{
			ID:    request.Device.ID,
			Brand: request.Device.Brand,
			Model: request.Device.Model,
		},
		Question:            request.Question,
		ToolRegistryVersion: AgentToolRegistryVersion,
		Deadline:            request.Deadline.UTC(),
	})
	if err != nil {
		return application.AgentResult{}, fmt.Errorf("encode agent request: %w", err)
	}
	requestCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	httpRequest, err := http.NewRequestWithContext(requestCtx, http.MethodPost, r.endpoint, bytes.NewReader(payload))
	if err != nil {
		return application.AgentResult{}, fmt.Errorf("build agent request: %w", err)
	}
	httpRequest.Header.Set("Accept", "application/json")
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("X-Internal-Shared-Secret", r.sharedSecret)
	httpRequest.Header.Set("X-Agent-Session-Token", request.SessionToken)
	response, err := r.client.Do(httpRequest)
	if err != nil {
		if errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
			return application.AgentResult{}, fmt.Errorf("%w: agent request timed out", domain.ErrDependency)
		}
		return application.AgentResult{}, fmt.Errorf("%w: agent request failed", domain.ErrDependency)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, r.maxResponseBytes+1))
	if err != nil {
		return application.AgentResult{}, fmt.Errorf("%w: read agent response", domain.ErrDependency)
	}
	if int64(len(body)) > r.maxResponseBytes {
		return application.AgentResult{}, fmt.Errorf("%w: agent response is too large", domain.ErrConflict)
	}
	if response.StatusCode != http.StatusOK {
		return application.AgentResult{}, agentHTTPError(response.StatusCode)
	}
	value, err := decodeAgentResult(body, request)
	if err != nil {
		return application.AgentResult{}, err
	}
	value.Provider = r.provider
	value.Model = r.model
	return value, nil
}

func agentHTTPError(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return domain.ErrUnauthorized
	case http.StatusForbidden:
		return domain.ErrForbidden
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return domain.ErrValidation
	case http.StatusBadGateway, http.StatusGatewayTimeout, http.StatusServiceUnavailable:
		return domain.ErrDependency
	default:
		return fmt.Errorf("%w: agent returned HTTP %d", domain.ErrDependency, status)
	}
}

func decodeAgentResult(body []byte, request application.AgentRunRequest) (application.AgentResult, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return application.AgentResult{}, fmt.Errorf("%w: invalid agent JSON", domain.ErrConflict)
	}
	providedHash, ok := raw["resultHash"]
	if !ok {
		return application.AgentResult{}, fmt.Errorf("%w: agent result hash is required", domain.ErrConflict)
	}
	canonical, err := canonicalAgentPayload(body)
	if err != nil {
		return application.AgentResult{}, fmt.Errorf("%w: hash agent result", domain.ErrConflict)
	}
	var expectedHash string
	if err := json.Unmarshal(providedHash, &expectedHash); err != nil || !validHash(expectedHash) {
		return application.AgentResult{}, fmt.Errorf("%w: invalid agent result hash", domain.ErrConflict)
	}
	sum := sha256.Sum256(canonical)
	if !strings.EqualFold(expectedHash, hex.EncodeToString(sum[:])) {
		return application.AgentResult{}, fmt.Errorf("%w: agent result hash mismatch", domain.ErrConflict)
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var wire agentResultWire
	if err := decoder.Decode(&wire); err != nil {
		return application.AgentResult{}, fmt.Errorf("%w: invalid agent result: %v", domain.ErrConflict, err)
	}
	if err := ensureAgentJSONEOF(decoder); err != nil {
		return application.AgentResult{}, fmt.Errorf("%w: invalid agent result: %v", domain.ErrConflict, err)
	}
	if wire.SchemaVersion != AgentResultSchemaVersion || wire.AgentRunID != request.RunID || wire.SessionID != request.Session.ID {
		return application.AgentResult{}, fmt.Errorf("%w: agent result correlation mismatch", domain.ErrConflict)
	}
	value := diagnosis.Result{
		Summary:            wire.Summary,
		Evidence:           append([]string(nil), wire.Evidence...),
		Steps:              append([]string(nil), wire.Steps...),
		UserSteps:          append([]string(nil), wire.UserSteps...),
		ProfessionalSteps:  append([]string(nil), wire.ProfessionalSteps...),
		Risks:              append([]string(nil), wire.Risks...),
		MissingInformation: append([]string(nil), wire.MissingInformation...),
		Uncertainty:        append([]string(nil), wire.Uncertainty...),
		ShouldEscalate:     wire.ShouldEscalate,
		HandoffReason:      wire.HandoffReason,
		ErrorClass:         wire.ErrorClass,
		ResultHash:         expectedHash,
		ToolSummaries:      append([]diagnosis.ToolSummary(nil), wire.ToolSummaries...),
		Citations:          make([]diagnosis.Citation, 0, len(wire.Citations)),
	}
	for _, citation := range wire.Citations {
		value.Citations = append(value.Citations, diagnosis.Citation{DocumentID: citation.DocumentID, RevisionID: citation.RevisionID, Title: citation.Title, Section: citation.Section, Page: citation.Page, SourceURL: citation.SourceURL, Excerpt: citation.Excerpt, KnowledgeLayer: citation.KnowledgeLayer, FirmwareFamilies: append([]string(nil), citation.FirmwareFamilies...), FirmwareVersions: append([]string(nil), citation.FirmwareVersions...)})
	}
	if err := value.Validate(); err != nil {
		return application.AgentResult{}, fmt.Errorf("%w: invalid diagnostic result", domain.ErrConflict)
	}
	var candidate *application.DraftCandidate
	if wire.WorkOrderDraft != nil {
		if wire.WorkOrderDraft.DeviceID != request.Device.ID || strings.TrimSpace(wire.WorkOrderDraft.Description) == "" {
			return application.AgentResult{}, fmt.Errorf("%w: draft device mismatch", domain.ErrConflict)
		}
		priority := workorder.Priority(wire.WorkOrderDraft.SuggestedPriority)
		if !priority.Valid() {
			return application.AgentResult{}, fmt.Errorf("%w: invalid draft priority", domain.ErrConflict)
		}
		candidate = &application.DraftCandidate{Description: wire.WorkOrderDraft.Description, SuggestedPriority: priority}
	}
	return application.AgentResult{Result: value, Draft: candidate}, nil
}

func canonicalAgentPayload(body []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value map[string]any
	if err := decoder.Decode(&value); err != nil || value == nil {
		if err == nil {
			err = errors.New("agent result must be a JSON object")
		}
		return nil, err
	}
	delete(value, "resultHash")
	// Match Python's ensure_ascii=False canonical form. The default Go encoder
	// escapes HTML characters, which would change the hash for valid excerpts
	// containing '<', '>' or '&'.
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "")
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(encoded.Bytes(), []byte{'\n'}), nil
}

func ensureAgentJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func validHash(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		if !(char >= '0' && char <= '9') && !(char >= 'a' && char <= 'f') && !(char >= 'A' && char <= 'F') {
			return false
		}
	}
	return true
}

type agentRequestWire struct {
	SchemaVersion       string          `json:"schemaVersion"`
	AgentRunID          uuid.UUID       `json:"agentRunId"`
	SessionID           uuid.UUID       `json:"sessionId"`
	ActorID             uuid.UUID       `json:"actorId"`
	Device              agentDeviceWire `json:"device"`
	Question            string          `json:"question"`
	ToolRegistryVersion string          `json:"toolRegistryVersion"`
	Deadline            time.Time       `json:"deadline"`
}

type agentDeviceWire struct {
	ID    uuid.UUID `json:"id"`
	Brand string    `json:"brand"`
	Model string    `json:"model"`
}

type agentResultWire struct {
	SchemaVersion      string                  `json:"schemaVersion"`
	AgentRunID         uuid.UUID               `json:"agentRunId"`
	SessionID          uuid.UUID               `json:"sessionId"`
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
	Citations          []citationWire          `json:"citations"`
	WorkOrderDraft     *draftCandidateWire     `json:"workOrderDraft,omitempty"`
	ToolSummaries      []diagnosis.ToolSummary `json:"toolSummaries,omitempty"`
	ErrorClass         string                  `json:"errorClass,omitempty"`
	ResultHash         string                  `json:"resultHash"`
}

type citationWire struct {
	DocumentID       uuid.UUID `json:"documentId"`
	RevisionID       uuid.UUID `json:"revisionId"`
	Title            string    `json:"title"`
	Section          string    `json:"section"`
	Page             int       `json:"page,omitempty"`
	SourceURL        string    `json:"sourceUrl"`
	Excerpt          string    `json:"excerpt"`
	KnowledgeLayer   string    `json:"knowledgeLayer,omitempty"`
	FirmwareFamilies []string  `json:"firmwareFamilies,omitempty"`
	FirmwareVersions []string  `json:"firmwareVersions,omitempty"`
}

type draftCandidateWire struct {
	DeviceID             uuid.UUID   `json:"deviceId"`
	Description          string      `json:"description"`
	FaultCode            string      `json:"faultCode,omitempty"`
	PerformedChecks      []string    `json:"performedChecks,omitempty"`
	SuggestedServiceType string      `json:"suggestedServiceType,omitempty"`
	SuggestedPriority    string      `json:"suggestedPriority"`
	AttachmentIDs        []uuid.UUID `json:"attachmentIds,omitempty"`
	KnowledgeCitationIDs []uuid.UUID `json:"knowledgeCitationIds,omitempty"`
}

var _ application.AgentRunner = (*HTTPRunner)(nil)
