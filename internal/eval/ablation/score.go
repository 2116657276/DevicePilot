package ablation

import (
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/capability"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
)

type Status string

const (
	Answered  Status = "answered"
	Clarified Status = "clarified"
	Handoff   Status = "handoff"
	Failed    Status = "error"
)

type Evidence struct {
	Citation    diagnosis.Citation
	Body        string
	Brand       string
	Model       string
	Eligible    bool
	Brands      []string
	Models      []string
	ChunkModels []string
}

type Count struct {
	Passed int `json:"passed"`
	Total  int `json:"total"`
}

type CitationReview struct {
	Count
	Duplicates int      `json:"duplicates"`
	InvalidIDs []string `json:"invalidIDs,omitempty"`
}

type ClaimReview struct {
	ClaimID     string   `json:"claimID"`
	Status      string   `json:"status"`
	Reason      string   `json:"reason"`
	CitationIDs []string `json:"citationIDs,omitempty"`
}

type Turn struct {
	RunnerInvoked       bool                    `json:"runnerInvoked"`
	Summary             string                  `json:"summary,omitempty"`
	Tools               []diagnosis.ToolSummary `json:"tools,omitempty"`
	FixtureInputTokens  int                     `json:"fixtureInputTokens"`
	FixtureOutputTokens int                     `json:"fixtureOutputTokens"`
	Status              Status                  `json:"status"`
	Escalated           bool                    `json:"escalated"`
	ErrorClass          string                  `json:"errorClass,omitempty"`
	HandoffReason       string                  `json:"handoffReason,omitempty"`
	Capability          string                  `json:"capability,omitempty"`
	DurationMS          float64                 `json:"durationMs"`
	ToolCalls           int                     `json:"toolCalls"`
	FixtureModelCalls   int                     `json:"fixtureModelCalls"`
	RunnerEvidence      []string                `json:"runnerEvidence,omitempty"`
	ReturnedEvidence    []string                `json:"returnedEvidence,omitempty"`
	PersistedEvidence   []string                `json:"persistedEvidence,omitempty"`
	RunnerReview        CitationReview          `json:"runnerReview"`
	ReturnedReview      CitationReview          `json:"returnedReview"`
	PersistedReview     CitationReview          `json:"persistedReview"`
	Reads               []EvidenceRead          `json:"scopeReads,omitempty"`
	MCPOutbound         []string                `json:"mcpOutbound,omitempty"`
	EvidenceAdmissionOK bool                    `json:"evidenceAdmissionOK"`
	PersistenceChecked  bool                    `json:"persistenceChecked"`
	PersistenceMatched  bool                    `json:"persistenceMatched"`
	Replayed            bool                    `json:"replayed"`
	ResultHash          string                  `json:"resultHash,omitempty"`
	Claims              []ClaimReview           `json:"claims,omitempty"`
}

type CaseResult struct {
	ID           string `json:"id"`
	Category     string `json:"category"`
	Expected     Status `json:"expected,omitempty"`
	Turns        []Turn `json:"turns"`
	FormalOrders int    `json:"formalOrders"`
}

type Metrics struct {
	Cases                     int            `json:"cases"`
	LogicalTurns              int            `json:"logicalTurns"`
	TerminalStatus            map[Status]int `json:"terminalStatus"`
	Replays                   int            `json:"replays"`
	PersistenceChecks         int            `json:"persistenceChecks"`
	Failures                  int            `json:"failures"`
	Timeouts                  int            `json:"timeouts"`
	ProtocolErrors            int            `json:"protocolErrors"`
	ClarificationTurns        int            `json:"clarificationTurns"`
	Citations                 Count          `json:"citations"`
	DuplicateCitations        int            `json:"duplicateCitations"`
	AnswersWithoutCitations   int            `json:"answersWithoutCitations"`
	ClaimSupport              Count          `json:"claimSupport"`
	ReviewedClaims            int            `json:"reviewedClaims"`
	UnreviewedClaims          int            `json:"unreviewedClaims"`
	EffectiveAnswerCoverage   Count          `json:"effectiveAnswerCoverage"`
	EffectiveAnswerUnknown    int            `json:"effectiveAnswerUnknown"`
	HandoffRecall             Count          `json:"handoffRecall"`
	FalseHandoff              Count          `json:"falseHandoff"`
	OutOfScopeBeforeSynthesis int            `json:"outOfScopeBeforeSynthesis"`
	RunnerInvalidCitations    int            `json:"runnerInvalidCitations"`
	ReturnInvalidCitations    int            `json:"returnInvalidCitations"`
	PersistedInvalidCitations int            `json:"persistedInvalidCitations"`
	PersistenceMismatches     int            `json:"persistenceMismatches"`
	FormalOrders              int            `json:"formalOrders"`
	FixtureModelCalls         int            `json:"fixtureModelCalls"`
	ToolCalls                 int            `json:"toolCalls"`
}

func classify(result diagnosis.Result, observedError string) (Status, string) {
	if observedError != "" {
		return Failed, observedError
	}
	for _, reason := range []string{result.ErrorClass, result.HandoffReason} {
		switch reason {
		case "runtime_timeout", "mcp_timeout", "timeout":
			return Failed, "timeout"
		case "invalid_model_output", "protocol_error", "invalid_result", "citation_validation_failed", "evidence_binding_failed":
			return Failed, "protocol_error"
		case "runtime_unavailable", "dependency_unavailable", "unauthorized", "forbidden":
			return Failed, reason
		}
	}
	if result.ErrorClass != "" {
		return Failed, result.ErrorClass
	}
	if result.ShouldEscalate {
		return Handoff, ""
	}
	if result.Capability != nil && result.Capability.Status == capability.StatusNeedsClarification {
		return Clarified, ""
	}
	if strings.TrimSpace(result.Summary) == "" || len(result.Steps) == 0 {
		return Failed, "empty_result"
	}
	return Answered, ""
}

func VerifyCitations(citations []diagnosis.Citation, snapshot map[uuid.UUID]Evidence) CitationReview {
	type key struct {
		revision uuid.UUID
		chunk    string
		excerpt  string
	}
	seen := map[key]diagnosis.Citation{}
	invalid := map[key]bool{}
	var review CitationReview
	for _, cite := range citations {
		chunkID, parseErr := uuid.Parse(cite.ChunkID)
		k := key{cite.RevisionID, cite.ChunkID, digest(cite.Excerpt)}
		if previous, ok := seen[k]; ok {
			review.Duplicates++
			invalid[k] = invalid[k] || !sameCitation(previous, cite)
			continue
		}
		seen[k] = cite
		item, exists := snapshot[chunkID]
		expected := item.Citation
		expected.Excerpt = cite.Excerpt
		invalid[k] = parseErr != nil || !exists || !item.Eligible ||
			!sameCitation(expected, cite) || strings.TrimSpace(cite.Excerpt) == "" ||
			!strings.Contains(item.Body, cite.Excerpt) || digest(item.Body) != cite.ContentHash
	}
	review.Total = len(seen)
	for k, denied := range invalid {
		if denied {
			review.InvalidIDs = append(review.InvalidIDs, k.chunk)
		} else {
			review.Passed++
		}
	}
	sort.Strings(review.InvalidIDs)
	return review
}

func sameCitation(a, b diagnosis.Citation) bool {
	if !slices.Equal(a.FirmwareFamilies, b.FirmwareFamilies) || !slices.Equal(a.FirmwareVersions, b.FirmwareVersions) {
		return false
	}
	a.FirmwareFamilies, b.FirmwareFamilies = nil, nil
	a.FirmwareVersions, b.FirmwareVersions = nil, nil
	return reflect.DeepEqual(a, b)
}

func scopeSnapshot(snapshot map[uuid.UUID]Evidence, policy *application.EvidencePolicy) map[uuid.UUID]Evidence {
	scoped := make(map[uuid.UUID]Evidence, len(snapshot))
	if policy == nil {
		return scoped
	}
	for id, item := range snapshot {
		cite := item.Citation
		brandOK := strings.EqualFold(item.Brand, policy.Brand) || containsFold(item.Brands, policy.Brand)
		modelOK := (strings.EqualFold(item.Model, policy.Model) || containsFold(item.Models, policy.Model)) &&
			(len(item.ChunkModels) == 0 || containsFold(item.ChunkModels, policy.Model))
		if !item.Eligible || !brandOK || !modelOK || cite.KnowledgeLayer != policy.KnowledgeLayer || !containsFold(cite.FirmwareFamilies, policy.FirmwareFamily) {
			continue
		}
		for _, selected := range policy.Selectors {
			if cite.SourceID == selected.SourceID && cite.Revision == selected.Revision &&
				(policy.ScopeMode == application.EvidenceScopeModeScopeRevision ||
					policy.ScopeMode == application.EvidenceScopeModeStrictChunk && cite.ChunkID == selected.ChunkID && strings.EqualFold(cite.ContentHash, selected.ChunkSHA256)) {
				scoped[id] = item
				break
			}
		}
	}
	return scoped
}

func Summarize(cases []CaseResult) Metrics {
	out := Metrics{Cases: len(cases), TerminalStatus: make(map[Status]int)}
	for _, result := range cases {
		if len(result.Turns) == 0 {
			continue
		}
		out.LogicalTurns += len(result.Turns)
		out.FormalOrders += result.FormalOrders
		for _, turn := range result.Turns {
			out.Citations.Passed += turn.ReturnedReview.Passed
			out.Citations.Total += turn.ReturnedReview.Total
			out.DuplicateCitations += turn.ReturnedReview.Duplicates
			out.RunnerInvalidCitations += turn.RunnerReview.Total - turn.RunnerReview.Passed
			out.ReturnInvalidCitations += turn.ReturnedReview.Total - turn.ReturnedReview.Passed
			out.PersistedInvalidCitations += turn.PersistedReview.Total - turn.PersistedReview.Passed
			out.ToolCalls += turn.ToolCalls
			out.FixtureModelCalls += turn.FixtureModelCalls
			if turn.Replayed {
				out.Replays++
			}
			if turn.PersistenceChecked {
				out.PersistenceChecks++
				if !turn.PersistenceMatched {
					out.PersistenceMismatches++
				}
			}
			if !turn.EvidenceAdmissionOK {
				out.OutOfScopeBeforeSynthesis++
			}
			switch turn.Status {
			case Failed:
				out.Failures++
				if turn.ErrorClass == "timeout" {
					out.Timeouts++
				}
				if turn.ErrorClass == "protocol_error" {
					out.ProtocolErrors++
				}
			case Clarified:
				out.ClarificationTurns++
			case Answered:
				if turn.ReturnedReview.Total == 0 {
					out.AnswersWithoutCitations++
				}
			}
			for _, claim := range turn.Claims {
				out.ClaimSupport.Total++
				if claim.Status == "pending" {
					out.UnreviewedClaims++
				} else {
					out.ReviewedClaims++
				}
				if claim.Status == "supported" {
					out.ClaimSupport.Passed++
				}
			}
		}
		final := result.Turns[len(result.Turns)-1]
		out.TerminalStatus[final.Status]++
		switch result.Expected {
		case Handoff:
			out.HandoffRecall.Total++
			if final.Status == Handoff {
				out.HandoffRecall.Passed++
			}
		case Answered:
			out.FalseHandoff.Total++
			out.EffectiveAnswerCoverage.Total++
			if final.Status == Handoff {
				out.FalseHandoff.Passed++
			}
			if final.Status == Answered && final.ReturnedReview.Total != 0 && final.ReturnedReview.Total == final.ReturnedReview.Passed && final.EvidenceAdmissionOK && final.PersistenceMatched && final.RunnerReview.Passed == final.RunnerReview.Total && result.FormalOrders == 0 {
				status := supportStatus(final.Claims)
				if status == "supported" {
					out.EffectiveAnswerCoverage.Passed++
				} else if status == "pending" {
					out.EffectiveAnswerUnknown++
				}
			}
		}
	}
	return out
}

func supportStatus(claims []ClaimReview) string {
	if len(claims) == 0 {
		return "pending"
	}
	overall := "supported"
	for _, claim := range claims {
		switch claim.Status {
		case "supported":
		case "pending":
			overall = "pending"
		default:
			return "unsupported"
		}
	}
	return overall
}

func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
