package ablation

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain"
	"github.com/2116657276/DevicePilot/internal/domain/diagnosis"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

type FixedRAG struct{ Tools *application.KnowledgeTools }

var (
	explicitFaultCode = regexp.MustCompile(`(?i)(?:\b[A-Z]{1,6}[-_]?\d{2,6}\b|#\d{5}\b)`)
	faultCodeContext  = regexp.MustCompile(`(?i)(?:错误(?:码|代码)|故障码|\b(?:error|fault)\s+code\b)\s*[:：=]?\s*$`)
)

func exactCode(question string) string {
	var codes []string
	for _, match := range explicitFaultCode.FindAllStringIndex(question, -1) {
		candidate := question[match[0]:match[1]]
		if !strings.HasPrefix(candidate, "#") && !faultCodeContext.MatchString(question[:match[0]]) {
			continue
		}
		code := strings.ToUpper(candidate)
		if !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	if len(codes) == 1 {
		return codes[0]
	}
	return ""
}

func (f FixedRAG) Run(ctx context.Context, req application.AgentRunRequest) (application.AgentResult, error) {
	if req.Evidence == nil || f.Tools == nil {
		return application.AgentResult{}, domain.ErrForbidden
	}
	policy := req.Evidence
	query := req.Question
	if len(req.Context.ConfirmedFacts) > 0 {
		query += "\n" + strings.Join(req.Context.ConfirmedFacts, "\n")
	}
	const limit = 5
	start := time.Now()
	tool := "search_knowledge"
	code := exactCode(req.Question)
	var hits []knowledge.SearchHit
	var err error
	if code != "" {
		tool = "lookup_fault_code"
		hits, err = f.Tools.LookupFaultCodeExternal(ctx, req.Actor, policy.Brand, policy.Model, code, "", limit)
	} else {
		hits, err = f.Tools.SearchKnowledgeWithFirmwareExternalDirect(ctx, req.Actor, query,
			policy.Brand, policy.Model, policy.FirmwareFamily, "", "", "", limit)
	}
	if err != nil {
		return application.AgentResult{}, err
	}
	var citations []diagnosis.Citation
	seen := map[uuid.UUID]bool{}
	for _, hit := range hits {
		if seen[hit.ChunkID] {
			continue
		}
		seen[hit.ChunkID] = true
		citations = append(citations, citationForHit(hit))
	}
	out := application.AgentResult{
		Provider: "fixture", Model: "fixed-rag-extractive-v2", Runtime: "go-fixture",
		SchemaVersion: "agent.result.v3", Route: "single", ToolCalls: 1, ToolTurns: 1,
		OrchestrationVersion: "fixed-rag.v2", SafetyPolicyVersion: "device-safety.v1",
	}
	result := diagnosis.Result{ToolSummaries: []diagnosis.ToolSummary{{
		ToolName: tool, Status: "success", DurationMS: int(time.Since(start).Milliseconds()), CitationCount: len(citations),
		ParameterHash: digest(strings.Join([]string{tool, query, code, policy.Brand, policy.Model, policy.FirmwareFamily}, "\x00")),
	}}}
	if !coversSelectors(policy, citations) {
		result.Summary = "本轮可用的已核验资料不足，转交人工。"
		result.Steps = []string{"请等待人工确认适用资料。"}
		result.ShouldEscalate = true
		result.HandoffReason = "no_evidence"
		result.ToolSummaries[0].Status = "empty"
		out.Route = "handoff"
	} else {
		result.Summary = citations[0].Excerpt
		result.Steps = []string{"请核对引文适用的型号和版本。"}
		result.Citations = citations
		out.ModelCalls = 1 // Deterministic synthesis, no external model call.
	}
	out.Result = result
	return out, nil
}

func coversSelectors(policy *application.EvidencePolicy, citations []diagnosis.Citation) bool {
	if len(citations) < max(1, policy.RequiredCitationCount) {
		return false
	}
	if policy.ScopeMode == application.EvidenceScopeModeScopeRevision {
		return true
	}
	covered := make(map[string]bool, len(policy.Selectors))
	for _, selector := range policy.Selectors {
		if covered[selector.ChunkID] || !slices.ContainsFunc(citations, func(c diagnosis.Citation) bool {
			return c.SourceID == selector.SourceID && c.Revision == selector.Revision && c.ChunkID == selector.ChunkID &&
				strings.EqualFold(c.ContentHash, selector.ChunkSHA256)
		}) {
			return false
		}
		covered[selector.ChunkID] = true
	}
	return len(covered) > 0
}
