package application

import (
	"context"
	"encoding/hex"
	"strings"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

type knowledgeEvidenceKey struct{}

// WithKnowledgeEvidencePolicy limits the evidence returned during an Agent turn.
func WithKnowledgeEvidencePolicy(ctx context.Context, policy EvidencePolicy) context.Context {
	return context.WithValue(ctx, knowledgeEvidenceKey{}, policy)
}

func knowledgeEvidencePolicy(ctx context.Context) (EvidencePolicy, bool) {
	policy, ok := ctx.Value(knowledgeEvidenceKey{}).(EvidencePolicy)
	return policy, ok
}

func (policy EvidencePolicy) AllowsKnowledgeHit(hit knowledge.SearchHit) bool {
	hash, err := hex.DecodeString(hit.ContentHash)
	if err != nil || len(hash) != 32 || hit.ChunkID == uuid.Nil || hit.RevisionID == uuid.Nil ||
		!containsFoldString(hit.ApplicableBrands, policy.Brand) ||
		!containsFoldString(hit.ApplicableModels, policy.Model) ||
		len(hit.ChunkApplicableModels) > 0 && !containsFoldString(hit.ChunkApplicableModels, policy.Model) ||
		!containsFoldString(hit.ApplicableFirmwareFamilies, policy.FirmwareFamily) ||
		string(hit.KnowledgeLayer) != policy.KnowledgeLayer {
		return false
	}
	switch policy.knowledgeScopeMode() {
	case EvidenceScopeModeScopeRevision:
		for _, selector := range policy.Selectors {
			if hit.SourceID == selector.SourceID && hit.SourceRevision == selector.Revision {
				return true
			}
		}
	case EvidenceScopeModeStrictChunk:
		for _, selector := range policy.Selectors {
			if hit.SourceID == selector.SourceID && hit.SourceRevision == selector.Revision &&
				hit.ChunkID.String() == selector.ChunkID && strings.EqualFold(hit.ContentHash, selector.ChunkSHA256) {
				return true
			}
		}
	}
	return false
}

func (policy EvidencePolicy) restrictKnowledgeQuery(q *knowledge.SearchQuery) bool {
	for _, pair := range [][2]string{{q.Brand, policy.Brand}, {q.Model, policy.Model}, {q.FirmwareFamily, policy.FirmwareFamily}, {string(q.KnowledgeLayer), policy.KnowledgeLayer}} {
		if pair[1] == "" || pair[0] != "" && !strings.EqualFold(pair[0], pair[1]) {
			return false
		}
	}
	if len(policy.Selectors) == 0 {
		return false
	}
	q.Brand, q.Model, q.FirmwareFamily = policy.Brand, policy.Model, policy.FirmwareFamily
	q.KnowledgeLayer = knowledge.KnowledgeLayer(policy.KnowledgeLayer)
	q.ExternalEgressOnly = true
	q.SourceBindings = make([]knowledge.SearchSourceBinding, 0, len(policy.Selectors))
	for _, selector := range policy.Selectors {
		binding := knowledge.SearchSourceBinding{SourceID: selector.SourceID, Revision: selector.Revision}
		switch policy.knowledgeScopeMode() {
		case EvidenceScopeModeScopeRevision:
		case EvidenceScopeModeStrictChunk:
			binding.ChunkID = selector.ChunkID
			binding.ChunkSHA256 = strings.ToLower(selector.ChunkSHA256)
			if binding.ChunkID == "" || binding.ChunkSHA256 == "" {
				return false
			}
		default:
			return false
		}
		q.SourceBindings = append(q.SourceBindings, binding)
	}
	return true
}

func (policy EvidencePolicy) knowledgeScopeMode() string {
	switch mode := strings.ToLower(strings.TrimSpace(policy.ScopeMode)); mode {
	case "":
		return effectiveEvidenceScopeMode(policy)
	case EvidenceScopeModeStrictChunk, EvidenceScopeModeScopeRevision:
		return mode
	default:
		return ""
	}
}
