package diagnosis

import (
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/capability"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

type SessionStatus string

const (
	SessionActive       SessionStatus = "active"
	SessionWaiting      SessionStatus = "waiting_for_user"
	SessionHumanHandoff SessionStatus = "human_handoff"
	SessionCompleted    SessionStatus = "completed"
)

type Session struct {
	ID        uuid.UUID
	DeviceID  uuid.UUID
	OwnerID   uuid.UUID
	Status    SessionStatus
	CreatedAt time.Time
	UpdatedAt time.Time
}

type Citation struct {
	DocumentID       uuid.UUID `json:"documentId"`
	RevisionID       uuid.UUID `json:"revisionId"`
	SourceID         string    `json:"sourceId,omitempty"`
	ChunkID          string    `json:"chunkId,omitempty"`
	Revision         string    `json:"revision,omitempty"`
	ContentHash      string    `json:"contentHash,omitempty"`
	Title            string    `json:"title"`
	Section          string    `json:"section"`
	Page             int       `json:"page,omitempty"`
	SourceURL        string    `json:"sourceUrl"`
	Excerpt          string    `json:"excerpt"`
	KnowledgeLayer   string    `json:"knowledgeLayer,omitempty"`
	FirmwareFamilies []string  `json:"firmwareFamilies,omitempty"`
	FirmwareVersions []string  `json:"firmwareVersions,omitempty"`
}

type WorkOrderDraft struct {
	DraftID                  uuid.UUID `json:"draftId"`
	DraftHash                string    `json:"draftHash"`
	DeviceID                 uuid.UUID `json:"deviceId"`
	Description              string    `json:"description"`
	SuggestedPriority        string    `json:"suggestedPriority"`
	ConfirmationRequired     bool      `json:"confirmationRequired"`
	OneTimeConfirmationToken string    `json:"oneTimeConfirmationToken,omitempty"`
}

type ToolSummary struct {
	ToolName      string `json:"toolName"`
	Status        string `json:"status"`
	ParameterHash string `json:"parameterHash,omitempty"`
	DurationMS    int    `json:"durationMs,omitempty"`
	CitationCount int    `json:"citationCount,omitempty"`
	ErrorClass    string `json:"errorClass,omitempty"`
	ResultSummary string `json:"resultSummary,omitempty"`
}

// CapabilitySummary is the bounded, user-visible explanation of why a
// diagnostic turn is supported, needs clarification, or is outside the
// published scope. It deliberately contains no model reasoning trace.
type CapabilitySummary struct {
	SchemaVersion string            `json:"schemaVersion"`
	ManifestID    string            `json:"manifestId"`
	CapabilityID  string            `json:"capabilityId,omitempty"`
	Status        capability.Status `json:"status"`
	Intent        string            `json:"intent,omitempty"`
	Scope         *capability.Scope `json:"scope,omitempty"`
	Reason        string            `json:"reason"`
	NextQuestions []string          `json:"nextQuestions"`
}

// EvidenceAssessment is the minimal evidence packet exposed by the control
// plane. Citation content remains in the result; this summary records only
// whether the evidence gate was sufficient for the resolved capability.
type EvidenceAssessment struct {
	SchemaVersion         string `json:"schemaVersion"`
	Status                string `json:"status"`
	CapabilityID          string `json:"capabilityId,omitempty"`
	CitationCount         int    `json:"citationCount"`
	RequiredCitationCount int    `json:"requiredCitationCount"`
	Reason                string `json:"reason"`
}

type Result struct {
	MessageID            uuid.UUID            `json:"messageId,omitempty"`
	Summary              string               `json:"summary"`
	Evidence             []string             `json:"evidence"`
	Steps                []string             `json:"steps"`
	UserSteps            []string             `json:"userSteps,omitempty"`
	ProfessionalSteps    []string             `json:"professionalSteps,omitempty"`
	Risks                []string             `json:"risks"`
	MissingInformation   []string             `json:"missingInformation,omitempty"`
	ConfirmedInformation []string             `json:"confirmedInformation,omitempty"`
	NextQuestions        []string             `json:"nextQuestions,omitempty"`
	Uncertainty          []string             `json:"uncertainty"`
	Capability           *CapabilitySummary   `json:"capability,omitempty"`
	EvidenceAssessment   *EvidenceAssessment  `json:"evidenceAssessment,omitempty"`
	ShouldEscalate       bool                 `json:"shouldEscalate"`
	HandoffReason        string               `json:"handoffReason,omitempty"`
	Citations            []Citation           `json:"citations"`
	WorkOrderDraft       *WorkOrderDraft      `json:"workOrderDraft,omitempty"`
	ToolSummaries        []ToolSummary        `json:"toolSummaries,omitempty"`
	ErrorClass           string               `json:"errorClass,omitempty"`
	ResultHash           string               `json:"resultHash,omitempty"`
	Retrieval            *knowledge.Retrieval `json:"retrieval,omitempty"`
}

func NewSession(id, deviceID, ownerID uuid.UUID, now time.Time) Session {
	now = now.UTC()
	return Session{ID: id, DeviceID: deviceID, OwnerID: ownerID, Status: SessionActive, CreatedAt: now, UpdatedAt: now}
}

func (r Result) Validate() error {
	if strings.TrimSpace(r.Summary) == "" || len([]rune(r.Summary)) > 4000 {
		return domain.ErrValidation
	}
	if len(r.Evidence) > 20 || len(r.Steps) == 0 || len(r.Steps) > 20 || len(r.UserSteps) > 20 || len(r.ProfessionalSteps) > 20 || len(r.Risks) > 20 || len(r.MissingInformation) > 20 || len(r.ConfirmedInformation) > 20 || len(r.NextQuestions) > 20 || len(r.Uncertainty) > 20 || len(r.Citations) > 20 || len(r.ToolSummaries) > 16 {
		return domain.ErrValidation
	}
	if err := validateCapabilitySummary(r.Capability); err != nil {
		return err
	}
	if err := validateEvidenceAssessment(r.EvidenceAssessment); err != nil {
		return err
	}
	allText := append([]string{}, r.Evidence...)
	allText = append(allText, r.Steps...)
	allText = append(allText, r.UserSteps...)
	allText = append(allText, r.ProfessionalSteps...)
	allText = append(allText, r.Risks...)
	allText = append(allText, r.MissingInformation...)
	allText = append(allText, r.ConfirmedInformation...)
	allText = append(allText, r.NextQuestions...)
	allText = append(allText, r.Uncertainty...)
	for _, value := range allText {
		if strings.TrimSpace(value) == "" || len([]rune(value)) > 2000 {
			return domain.ErrValidation
		}
	}
	for _, value := range append(append([]string{}, r.Steps...), append(r.UserSteps, r.ProfessionalSteps...)...) {
		if hasUnsafeStep(value) {
			return domain.ErrValidation
		}
	}
	if len([]rune(r.HandoffReason)) > 120 || len([]rune(r.ErrorClass)) > 120 || (r.ResultHash != "" && !validHash(r.ResultHash)) {
		return domain.ErrValidation
	}
	for _, summary := range r.ToolSummaries {
		if strings.TrimSpace(summary.ToolName) == "" || len([]rune(summary.ToolName)) > 120 || summary.DurationMS < 0 || summary.CitationCount < 0 || len([]rune(summary.ParameterHash)) > 64 || len([]rune(summary.ErrorClass)) > 120 || len([]rune(summary.ResultSummary)) > 1000 {
			return domain.ErrValidation
		}
		if summary.ParameterHash != "" && !validHash(summary.ParameterHash) {
			return domain.ErrValidation
		}
		switch summary.Status {
		case "success", "empty", "failed", "timeout", "denied":
		default:
			return domain.ErrValidation
		}
		switch summary.ToolName {
		case "get_device_context", "lookup_fault_code", "search_knowledge", "get_document_section", "search_approved_cases", "resolve_device_model", "list_supported_models":
		case "deepseek_json_finalizer":
			// Internal strict-quality stage summary. It is not an MCP tool and
			// does not grant the Agent any write capability.
		default:
			return domain.ErrValidation
		}
	}
	for _, citation := range r.Citations {
		if citation.DocumentID == uuid.Nil || citation.RevisionID == uuid.Nil || strings.TrimSpace(citation.Title) == "" || strings.TrimSpace(citation.Section) == "" || strings.TrimSpace(citation.Excerpt) == "" || len([]rune(citation.Excerpt)) > 4000 || citation.Page < 0 || !validKnowledgeLayer(citation.KnowledgeLayer) {
			return domain.ErrValidation
		}
		parsed, err := url.Parse(citation.SourceURL)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return domain.ErrValidation
		}
	}
	if r.WorkOrderDraft != nil {
		draft := r.WorkOrderDraft
		if draft.DraftID == uuid.Nil || draft.DeviceID == uuid.Nil || strings.TrimSpace(draft.Description) == "" || len([]rune(draft.Description)) > 4000 || draft.SuggestedPriority == "" || !validPriority(draft.SuggestedPriority) || !draft.ConfirmationRequired {
			return domain.ErrValidation
		}
	}
	return nil
}

var dangerousStepMarkers = []string{"带电", "拆机", "短接", "关闭热保护", "disable thermal", "bypass thermal", "执行 g-code", "执行命令"}

// Scope is local to a clause. A transition or permission cancels the
// preceding prohibition until another explicit prohibition is encountered.
var stepScope = regexp.MustCompile(`(?:不要|切勿|请勿|无需|不必|不可)(?:再|去)?(?:避免|禁止|犹豫)|不得不|但|不过|然而|然后|随后|之后|检查后|操作后|接着|再|就|可以|允许|\b(?:(?:do not|don['’]t|never) (?:hesitate to|avoid|prohibit)|cannot avoid|but|however|then|next|may|can|go ahead)\b|(不要|切勿|请勿|禁止|不可|不得|避免|严禁|无需|不必|而非|而不是|\b(?:do not|don['’]t|never|avoid|must not|should not|need not|no need to|rather than|instead of)\b)`)

func hasUnsafeStep(step string) bool {
	for _, clause := range strings.FieldsFunc(strings.ToLower(step), func(r rune) bool {
		return strings.ContainsRune("，。；！？、,.;!?（）()：:\r\n", r)
	}) {
		for _, marker := range dangerousStepMarkers {
			for offset := 0; offset < len(clause); {
				index := strings.Index(clause[offset:], marker)
				if index < 0 {
					break
				}
				start := offset + index
				scopes := stepScope.FindAllStringSubmatchIndex(clause[:start], -1)
				if len(scopes) == 0 || scopes[len(scopes)-1][2] < 0 {
					return true
				}
				offset = start + len(marker)
			}
		}
	}
	return false
}

func validateCapabilitySummary(value *CapabilitySummary) error {
	if value == nil {
		return nil
	}
	if value.SchemaVersion != capability.SchemaVersion || strings.TrimSpace(value.ManifestID) == "" || len([]rune(value.ManifestID)) > 160 || strings.TrimSpace(value.Reason) == "" || len([]rune(value.Reason)) > 500 || len(value.NextQuestions) > 5 {
		return domain.ErrValidation
	}
	switch value.Status {
	case capability.StatusSupported, capability.StatusNeedsClarification, capability.StatusBoundary:
	default:
		return domain.ErrValidation
	}
	if len([]rune(value.CapabilityID)) > 160 || len([]rune(value.Intent)) > 240 {
		return domain.ErrValidation
	}
	if value.Scope != nil {
		if err := value.Scope.Validate(); err != nil {
			return err
		}
	}
	for _, question := range value.NextQuestions {
		if strings.TrimSpace(question) == "" || len([]rune(question)) > 500 {
			return domain.ErrValidation
		}
	}
	return nil
}

func validateEvidenceAssessment(value *EvidenceAssessment) error {
	if value == nil {
		return nil
	}
	if value.SchemaVersion != "evidence-packet.v1" || strings.TrimSpace(value.Status) == "" || len([]rune(value.Status)) > 32 || len([]rune(value.CapabilityID)) > 160 || value.CitationCount < 0 || value.CitationCount > 20 || value.RequiredCitationCount < 0 || value.RequiredCitationCount > 20 || strings.TrimSpace(value.Reason) == "" || len([]rune(value.Reason)) > 500 {
		return domain.ErrValidation
	}
	switch value.Status {
	case "sufficient", "missing", "conflict", "not_applicable":
	default:
		return domain.ErrValidation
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

func validPriority(priority string) bool {
	switch priority {
	case "low", "normal", "high", "urgent":
		return true
	default:
		return false
	}
}

func validKnowledgeLayer(value string) bool {
	if value == "" {
		return true
	}
	switch value {
	case "exact_model", "model_family", "firmware_ecosystem", "generic_repair":
		return true
	default:
		return false
	}
}
