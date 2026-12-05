package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
)

const (
	AgentRequestSchemaVersion = "agent.request.v3"
	AgentResultSchemaVersion  = "agent.result.v3"
	AgentToolRegistryVersion  = "knowledge.read.v1"
	agentRunPath              = "/internal/v3/agent/run"
	defaultAgentTimeout       = 30 * time.Second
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

func NewPiHTTPRunner(options HTTPRunnerOptions) (*HTTPRunner, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(options.BaseURL), "/")
	parsed, err := url.Parse(baseURL)
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" || (parsed.Path != "" && parsed.Path != "/") || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || !isLoopbackHost(parsed.Hostname()) {
		return nil, fmt.Errorf("%w: invalid AI service URL", domain.ErrValidation)
	}
	if strings.TrimSpace(options.SharedSecret) == "" {
		return nil, fmt.Errorf("%w: internal shared secret is required", domain.ErrValidation)
	}
	if options.Client == nil {
		options.Client = &http.Client{}
	}
	// The request carries the internal shared secret and opaque session token.
	// Never follow a redirect, even if the first hop is loopback: a local
	// process could otherwise redirect those credentials to another origin.
	client := *options.Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	options.Client = &client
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

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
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
		Question: request.Question,
		Context: agentConversationWire{
			Turn:                    min(request.Context.Turn, 1000),
			ConfirmedFacts:          agentContextTexts(request.Context.ConfirmedFacts, 8),
			ConfirmedIntent:         request.Context.ConfirmedIntent,
			ConfirmedFirmwareFamily: request.Context.ConfirmedFirmwareFamily,
			CapabilityID:            request.Context.CapabilityID,
			CapabilityStatus:        string(request.Context.CapabilityStatus),
			OutstandingQuestions:    agentContextTexts(request.Context.OutstandingQuestions, 4),
		},
		EvidencePolicy:      evidencePolicyWire(request.Evidence),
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
	value, err := decodePiAgentResult(body, request)
	if err != nil {
		return application.AgentResult{}, err
	}
	if value.Draft != nil && r.model != "local-fixed-response" {
		return application.AgentResult{}, fmt.Errorf("%w: draft candidate requires the local fixture", domain.ErrConflict)
	}
	value.Provider = r.provider
	value.Model = r.model
	if value.SchemaVersion == "" {
		value.SchemaVersion = AgentResultSchemaVersion
	}
	if value.Runtime == "" {
		value.Runtime = "pi"
	}
	if value.Route == "" {
		value.Route = "single"
		if value.Result.ShouldEscalate {
			value.Route = "handoff"
		}
	}
	return value, nil
}

// Older results can contain longer text than the V3 conversation window
// accepts. Omit oversized entries so a partial fact cannot change meaning.
func agentContextTexts(values []string, maxItems int) []string {
	texts := make([]string, 0, min(maxItems, len(values)))
	for _, value := range values {
		value = strings.TrimSpace(value)
		units := 0
		for _, r := range value {
			units += utf16.RuneLen(r)
		}
		if units > 0 && units <= 240 {
			texts = append(texts, value)
			if len(texts) == maxItems {
				break
			}
		}
	}
	return texts
}

func (r *HTTPRunner) RuntimeMetadata() (runtime, schemaVersion, orchestrationVersion string) {
	return "pi", AgentResultSchemaVersion, "pi-single.v2"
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
	SchemaVersion       string                   `json:"schemaVersion"`
	AgentRunID          uuid.UUID                `json:"agentRunId"`
	SessionID           uuid.UUID                `json:"sessionId"`
	ActorID             uuid.UUID                `json:"actorId"`
	Device              agentDeviceWire          `json:"device"`
	Question            string                   `json:"question"`
	Context             agentConversationWire    `json:"context"`
	EvidencePolicy      *agentEvidencePolicyWire `json:"evidencePolicy,omitempty"`
	ToolRegistryVersion string                   `json:"toolRegistryVersion"`
	Deadline            time.Time                `json:"deadline"`
}

type agentConversationWire struct {
	Turn                    int      `json:"turn"`
	ConfirmedFacts          []string `json:"confirmedFacts"`
	ConfirmedIntent         string   `json:"confirmedIntent"`
	ConfirmedFirmwareFamily string   `json:"confirmedFirmwareFamily"`
	CapabilityID            string   `json:"capabilityId"`
	CapabilityStatus        string   `json:"capabilityStatus"`
	OutstandingQuestions    []string `json:"outstandingQuestions"`
}

type agentEvidencePolicyWire struct {
	CapabilityID          string                      `json:"capabilityId"`
	ManifestID            string                      `json:"manifestId"`
	Brand                 string                      `json:"brand,omitempty"`
	Model                 string                      `json:"model,omitempty"`
	FirmwareFamily        string                      `json:"firmwareFamily,omitempty"`
	KnowledgeLayer        string                      `json:"knowledgeLayer,omitempty"`
	ScopeMode             string                      `json:"scopeMode,omitempty"`
	RequiredCitationCount int                         `json:"requiredCitationCount"`
	Selectors             []agentEvidenceSelectorWire `json:"selectors"`
}

type agentEvidenceSelectorWire struct {
	SourceID    string `json:"sourceId"`
	Revision    string `json:"revision"`
	ChunkID     string `json:"chunkId,omitempty"`
	ChunkSHA256 string `json:"chunkSha256,omitempty"`
}

func evidencePolicyWire(value *application.EvidencePolicy) *agentEvidencePolicyWire {
	if value == nil {
		return nil
	}
	result := &agentEvidencePolicyWire{CapabilityID: value.CapabilityID, ManifestID: value.ManifestID, Brand: value.Brand, Model: value.Model, FirmwareFamily: value.FirmwareFamily, KnowledgeLayer: value.KnowledgeLayer, ScopeMode: value.ScopeMode, RequiredCitationCount: value.RequiredCitationCount, Selectors: make([]agentEvidenceSelectorWire, 0, len(value.Selectors))}
	for _, selector := range value.Selectors {
		result.Selectors = append(result.Selectors, agentEvidenceSelectorWire{SourceID: selector.SourceID, Revision: selector.Revision, ChunkID: selector.ChunkID, ChunkSHA256: selector.ChunkSHA256})
	}
	return result
}

type agentDeviceWire struct {
	ID    uuid.UUID `json:"id"`
	Brand string    `json:"brand"`
	Model string    `json:"model"`
}

var _ application.AgentRunner = (*HTTPRunner)(nil)
