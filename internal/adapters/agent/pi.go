package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
)

type piAgentResultWire struct {
	SchemaVersion  string                  `json:"schemaVersion"`
	AgentRunID     uuid.UUID               `json:"agentRunId"`
	SessionID      uuid.UUID               `json:"sessionId"`
	Route          string                  `json:"route"`
	Diagnostic     piDiagnosticWire        `json:"diagnostic"`
	Contributions  []piContributionWire    `json:"contributions"`
	SafetyDecision piSafetyDecisionWire    `json:"safetyDecision"`
	Usage          piUsageWire             `json:"usage"`
	ToolSummaries  []diagnosis.ToolSummary `json:"toolSummaries"`
	ResultHash     string                  `json:"resultHash"`
}

type citationWire struct {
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

type piDiagnosticWire struct {
	Summary              string         `json:"summary"`
	Evidence             []string       `json:"evidence"`
	Steps                []string       `json:"steps"`
	UserSteps            []string       `json:"userSteps"`
	ProfessionalSteps    []string       `json:"professionalSteps"`
	Risks                []string       `json:"risks"`
	MissingInformation   []string       `json:"missingInformation"`
	ConfirmedInformation []string       `json:"confirmedInformation"`
	NextQuestions        []string       `json:"nextQuestions"`
	Uncertainty          []string       `json:"uncertainty"`
	ShouldEscalate       bool           `json:"shouldEscalate"`
	HandoffReason        *string        `json:"handoffReason"`
	Citations            []citationWire `json:"citations"`
}

type piSafetyDecisionWire struct {
	Decision      string   `json:"decision"`
	ReasonCodes   []string `json:"reasonCodes"`
	PolicyVersion string   `json:"policyVersion"`
}

type piUsageWire struct {
	ModelCalls           int     `json:"modelCalls"`
	ToolCalls            int     `json:"toolCalls"`
	ToolTurns            int     `json:"toolTurns"`
	DeferredToolCalls    int     `json:"deferredToolCalls"`
	CancellationReason   *string `json:"cancellationReason"`
	OrchestrationVersion string  `json:"orchestrationVersion"`
	SafetyPolicyVersion  string  `json:"safetyPolicyVersion"`
	InputTokens          int     `json:"inputTokens"`
	OutputTokens         int     `json:"outputTokens"`
	EstimatedCostUSD     float64 `json:"estimatedCostUsd"`
	DurationMS           int     `json:"durationMs"`
}

type piContributionWire struct {
	Role               string                  `json:"role"`
	Status             string                  `json:"status"`
	ClaimSummaries     []string                `json:"claimSummaries"`
	CitationIndexes    []int                   `json:"citationIndexes"`
	Conflicts          []string                `json:"conflicts"`
	MissingInformation []string                `json:"missingInformation"`
	ToolSummaries      []diagnosis.ToolSummary `json:"toolSummaries"`
	Usage              piContributionUsageWire `json:"usage"`
}

type piContributionUsageWire struct {
	ModelCalls int `json:"modelCalls"`
	ToolCalls  int `json:"toolCalls"`
}

func decodePiAgentResult(body []byte, request application.AgentRunRequest) (application.AgentResult, error) {
	if err := validateNoUnpairedJSONSurrogates(body); err != nil {
		return application.AgentResult{}, fmt.Errorf("%w: invalid agent Unicode", domain.ErrConflict)
	}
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
	if err := json.Unmarshal(providedHash, &expectedHash); err != nil || !validHash(expectedHash) || expectedHash != strings.ToLower(expectedHash) {
		return application.AgentResult{}, fmt.Errorf("%w: invalid agent result hash", domain.ErrConflict)
	}
	sum := sha256.Sum256(canonical)
	if expectedHash != hex.EncodeToString(sum[:]) {
		return application.AgentResult{}, fmt.Errorf("%w: agent result hash mismatch", domain.ErrConflict)
	}
	if err := validatePiResultRequiredFields(raw); err != nil {
		return application.AgentResult{}, fmt.Errorf("%w: %v", domain.ErrConflict, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var wire piAgentResultWire
	if err := decoder.Decode(&wire); err != nil {
		return application.AgentResult{}, fmt.Errorf("%w: invalid pi agent result: %v", domain.ErrConflict, err)
	}
	if err := ensureAgentJSONEOF(decoder); err != nil {
		return application.AgentResult{}, fmt.Errorf("%w: invalid pi agent result: %v", domain.ErrConflict, err)
	}
	if (wire.SchemaVersion != "agent.result.v2" && wire.SchemaVersion != "agent.result.v3") || wire.AgentRunID != request.RunID || wire.SessionID != request.Session.ID {
		return application.AgentResult{}, fmt.Errorf("%w: pi agent result correlation mismatch", domain.ErrConflict)
	}
	if !validPiRoute(wire.Route) || !validPiSafetyDecision(wire.SafetyDecision.Decision) || wire.SafetyDecision.PolicyVersion != "device-safety.v1" || wire.Usage.SafetyPolicyVersion != "device-safety.v1" || (wire.Route == "team" && wire.Usage.OrchestrationVersion != "pi-routed.v1") || (wire.Route != "team" && wire.Usage.OrchestrationVersion != "pi-single.v2") {
		return application.AgentResult{}, fmt.Errorf("%w: invalid pi orchestration metadata", domain.ErrConflict)
	}
	if wire.Usage.ModelCalls < 0 || wire.Usage.ModelCalls > 10 || wire.Usage.ToolCalls < 0 || wire.Usage.ToolCalls > 10 || wire.Usage.ToolTurns < 0 || wire.Usage.ToolTurns > 10 || (wire.Route != "team" && wire.Usage.ToolTurns > 8) || wire.Usage.DeferredToolCalls < 0 || wire.Usage.DeferredToolCalls > 64 || wire.Usage.InputTokens < 0 || wire.Usage.OutputTokens < 0 || wire.Usage.EstimatedCostUSD < 0 || wire.Usage.DurationMS < 0 || (wire.Route != "team" && (wire.Usage.ToolCalls > wire.Usage.ToolTurns || wire.Usage.ToolTurns > wire.Usage.ModelCalls)) {
		return application.AgentResult{}, fmt.Errorf("%w: invalid pi usage metadata", domain.ErrConflict)
	}
	cancellationReason := ""
	if wire.Usage.CancellationReason != nil {
		cancellationReason = *wire.Usage.CancellationReason
		if cancellationReason != "runtime_timeout" && cancellationReason != "mcp_timeout" {
			return application.AgentResult{}, fmt.Errorf("%w: invalid pi cancellation metadata", domain.ErrConflict)
		}
	}
	handoffReason := ""
	if wire.Diagnostic.HandoffReason != nil {
		handoffReason = *wire.Diagnostic.HandoffReason
		if handoffReason == "" || handoffReason != strings.TrimSpace(handoffReason) {
			return application.AgentResult{}, fmt.Errorf("%w: invalid pi handoff reason", domain.ErrConflict)
		}
	}
	if wire.Route == "team" {
		if len(wire.Contributions) == 0 || len(wire.Contributions) > 2 {
			return application.AgentResult{}, fmt.Errorf("%w: pi team contributions must contain one or two fixed specialists", domain.ErrConflict)
		}
		seenRoles := map[string]bool{}
		for _, contribution := range wire.Contributions {
			if (contribution.Role != "manual_researcher" && contribution.Role != "case_researcher") || seenRoles[contribution.Role] || (contribution.Status != "completed" && contribution.Status != "partial" && contribution.Status != "failed") || contribution.Usage.ModelCalls < 0 || contribution.Usage.ModelCalls > 3 || contribution.Usage.ToolCalls < 0 || contribution.Usage.ToolCalls > 5 {
				return application.AgentResult{}, fmt.Errorf("%w: invalid pi specialist contribution", domain.ErrConflict)
			}
			seenRoles[contribution.Role] = true
		}
	} else if len(wire.Contributions) != 0 {
		return application.AgentResult{}, fmt.Errorf("%w: pi single-runtime contributions must be empty", domain.ErrConflict)
	}
	if wire.Route == "handoff" {
		if !wire.Diagnostic.ShouldEscalate || handoffReason == "" || wire.SafetyDecision.Decision != "handoff" || !containsString(wire.SafetyDecision.ReasonCodes, handoffReason) || (cancellationReason != "" && cancellationReason != handoffReason) {
			return application.AgentResult{}, fmt.Errorf("%w: inconsistent pi handoff metadata", domain.ErrConflict)
		}
	} else if wire.Diagnostic.ShouldEscalate || handoffReason != "" || wire.SafetyDecision.Decision != "allow" || cancellationReason != "" || wire.Usage.ModelCalls < 1 {
		return application.AgentResult{}, fmt.Errorf("%w: inconsistent pi completion metadata", domain.ErrConflict)
	}
	nextQuestions := append([]string(nil), wire.Diagnostic.NextQuestions...)
	if len(nextQuestions) == 0 {
		nextQuestions = append([]string(nil), wire.Diagnostic.MissingInformation...)
	}
	value := diagnosis.Result{
		Summary: wire.Diagnostic.Summary, Evidence: append([]string(nil), wire.Diagnostic.Evidence...), Steps: append([]string(nil), wire.Diagnostic.Steps...),
		UserSteps: append([]string(nil), wire.Diagnostic.UserSteps...), ProfessionalSteps: append([]string(nil), wire.Diagnostic.ProfessionalSteps...),
		Risks: append([]string(nil), wire.Diagnostic.Risks...), MissingInformation: append([]string(nil), wire.Diagnostic.MissingInformation...),
		ConfirmedInformation: append([]string(nil), wire.Diagnostic.ConfirmedInformation...), NextQuestions: nextQuestions,
		Uncertainty: append([]string(nil), wire.Diagnostic.Uncertainty...), ShouldEscalate: wire.Diagnostic.ShouldEscalate,
		HandoffReason: handoffReason, ResultHash: expectedHash, ToolSummaries: append([]diagnosis.ToolSummary(nil), wire.ToolSummaries...),
		Citations: make([]diagnosis.Citation, 0, len(wire.Diagnostic.Citations)),
	}
	for _, summary := range wire.ToolSummaries {
		if !validHash(summary.ParameterHash) || summary.ParameterHash != strings.ToLower(summary.ParameterHash) {
			return application.AgentResult{}, fmt.Errorf("%w: invalid pi tool parameter hash", domain.ErrConflict)
		}
		if summary.ErrorClass == "tool_call_deferred" {
			return application.AgentResult{}, fmt.Errorf("%w: deferred tool calls are aggregate-only metadata", domain.ErrConflict)
		}
	}
	attemptedSummaryCount := 0
	for _, summary := range wire.ToolSummaries {
		if summary.Status != "denied" {
			attemptedSummaryCount++
		}
	}
	if attemptedSummaryCount > wire.Usage.ToolCalls {
		return application.AgentResult{}, fmt.Errorf("%w: pi tool summary count exceeds attempted calls", domain.ErrConflict)
	}
	hardDeadlinePrefix := wire.Route == "handoff" && handoffReason == "runtime_timeout" && cancellationReason == "runtime_timeout"
	if attemptedSummaryCount < wire.Usage.ToolCalls && !hardDeadlinePrefix {
		return application.AgentResult{}, fmt.Errorf("%w: incomplete pi tool summaries require runtime timeout", domain.ErrConflict)
	}
	for _, citation := range wire.Diagnostic.Citations {
		value.Citations = append(value.Citations, diagnosis.Citation{DocumentID: citation.DocumentID, RevisionID: citation.RevisionID, SourceID: citation.SourceID, ChunkID: citation.ChunkID, Revision: citation.Revision, ContentHash: citation.ContentHash, Title: citation.Title, Section: citation.Section, Page: citation.Page, SourceURL: citation.SourceURL, Excerpt: citation.Excerpt, KnowledgeLayer: citation.KnowledgeLayer, FirmwareFamilies: append([]string(nil), citation.FirmwareFamilies...), FirmwareVersions: append([]string(nil), citation.FirmwareVersions...)})
	}
	if err := value.Validate(); err != nil {
		return application.AgentResult{}, fmt.Errorf("%w: invalid pi diagnostic result", domain.ErrConflict)
	}
	return application.AgentResult{
		Result: value, SchemaVersion: wire.SchemaVersion, Runtime: "pi", Route: wire.Route,
		ModelCalls: wire.Usage.ModelCalls, ToolCalls: wire.Usage.ToolCalls, InputTokens: wire.Usage.InputTokens,
		ToolTurns: wire.Usage.ToolTurns, DeferredToolCalls: wire.Usage.DeferredToolCalls, CancellationReason: cancellationReason,
		OutputTokens: wire.Usage.OutputTokens, EstimatedCostUSD: wire.Usage.EstimatedCostUSD,
		OrchestrationVersion: wire.Usage.OrchestrationVersion, SafetyPolicyVersion: wire.Usage.SafetyPolicyVersion,
	}, nil
}

func validateNoUnpairedJSONSurrogates(body []byte) error {
	inString := false
	for index := 0; index < len(body); index++ {
		switch body[index] {
		case '"':
			inString = !inString
		case '\\':
			if !inString || index+1 >= len(body) {
				continue
			}
			if body[index+1] != 'u' {
				index++
				continue
			}
			unit, ok := jsonHexUnit(body, index+2)
			if !ok {
				continue
			}
			if unit >= 0xd800 && unit <= 0xdbff {
				if index+11 >= len(body) || body[index+6] != '\\' || body[index+7] != 'u' {
					return fmt.Errorf("unpaired high surrogate")
				}
				low, lowOK := jsonHexUnit(body, index+8)
				if !lowOK || low < 0xdc00 || low > 0xdfff {
					return fmt.Errorf("unpaired high surrogate")
				}
				index += 11
			} else if unit >= 0xdc00 && unit <= 0xdfff {
				return fmt.Errorf("unpaired low surrogate")
			} else {
				index += 5
			}
		}
	}
	return nil
}

func jsonHexUnit(body []byte, start int) (uint16, bool) {
	if start+4 > len(body) {
		return 0, false
	}
	var value uint16
	for _, char := range body[start : start+4] {
		value <<= 4
		switch {
		case char >= '0' && char <= '9':
			value += uint16(char - '0')
		case char >= 'a' && char <= 'f':
			value += uint16(char-'a') + 10
		case char >= 'A' && char <= 'F':
			value += uint16(char-'A') + 10
		default:
			return 0, false
		}
	}
	return value, true
}

func validatePiResultRequiredFields(raw map[string]json.RawMessage) error {
	if err := requirePiFields(raw, "result", []string{
		"schemaVersion", "agentRunId", "sessionId", "route", "diagnostic", "contributions", "safetyDecision", "usage", "toolSummaries", "resultHash",
	}, nil); err != nil {
		return err
	}
	diagnostic, err := requirePiObject(raw["diagnostic"], "diagnostic")
	if err != nil {
		return err
	}
	if err := requirePiFields(diagnostic, "diagnostic", []string{
		"summary", "evidence", "steps", "userSteps", "professionalSteps", "risks", "uncertainty", "missingInformation", "shouldEscalate", "handoffReason", "citations",
	}, map[string]bool{"handoffReason": true}); err != nil {
		return err
	}
	safety, err := requirePiObject(raw["safetyDecision"], "safetyDecision")
	if err != nil {
		return err
	}
	if err := requirePiFields(safety, "safetyDecision", []string{"decision", "reasonCodes", "policyVersion"}, nil); err != nil {
		return err
	}
	usage, err := requirePiObject(raw["usage"], "usage")
	if err != nil {
		return err
	}
	if err := requirePiFields(usage, "usage", []string{
		"modelCalls", "toolCalls", "toolTurns", "deferredToolCalls", "cancellationReason", "orchestrationVersion",
		"safetyPolicyVersion", "inputTokens", "outputTokens", "estimatedCostUsd", "durationMs",
	}, map[string]bool{"cancellationReason": true}); err != nil {
		return err
	}
	if _, err := requirePiArray(raw["contributions"], "contributions"); err != nil {
		return err
	}
	toolSummaries, err := requirePiArray(raw["toolSummaries"], "toolSummaries")
	if err != nil {
		return err
	}
	for index, item := range toolSummaries {
		object, objectErr := requirePiObject(item, fmt.Sprintf("toolSummaries[%d]", index))
		if objectErr != nil {
			return objectErr
		}
		if objectErr = requirePiFields(object, fmt.Sprintf("toolSummaries[%d]", index), []string{
			"toolName", "status", "parameterHash", "durationMs", "citationCount", "errorClass", "resultSummary",
		}, map[string]bool{"errorClass": true, "resultSummary": true}); objectErr != nil {
			return objectErr
		}
	}
	citations, err := requirePiArray(diagnostic["citations"], "diagnostic.citations")
	if err != nil {
		return err
	}
	for index, item := range citations {
		object, objectErr := requirePiObject(item, fmt.Sprintf("diagnostic.citations[%d]", index))
		if objectErr != nil {
			return objectErr
		}
		if objectErr = requirePiFields(object, fmt.Sprintf("diagnostic.citations[%d]", index), []string{
			"documentId", "revisionId", "title", "section", "sourceUrl", "excerpt", "knowledgeLayer", "firmwareFamilies", "firmwareVersions",
		}, nil); objectErr != nil {
			return objectErr
		}
	}
	return nil
}

func requirePiObject(raw json.RawMessage, path string) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &object) != nil || object == nil {
		return nil, fmt.Errorf("pi %s object is required", path)
	}
	return object, nil
}

func requirePiArray(raw json.RawMessage, path string) ([]json.RawMessage, error) {
	var items []json.RawMessage
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || json.Unmarshal(raw, &items) != nil || items == nil {
		return nil, fmt.Errorf("pi %s array is required", path)
	}
	return items, nil
}

func requirePiFields(object map[string]json.RawMessage, path string, fields []string, nullable map[string]bool) error {
	for _, field := range fields {
		value, ok := object[field]
		if !ok {
			return fmt.Errorf("pi %s.%s is required", path, field)
		}
		if !nullable[field] && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("pi %s.%s cannot be null", path, field)
		}
	}
	return nil
}

func containsString(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}

func validPiRoute(value string) bool {
	return value == "single" || value == "team" || value == "handoff"
}

func validPiSafetyDecision(value string) bool {
	return value == "allow" || value == "revise" || value == "handoff"
}
