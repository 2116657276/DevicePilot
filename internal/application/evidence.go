package application

import (
	"strings"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain/capability"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
)

const evidencePacketSchemaVersion = "evidence-packet.v1"

func assessEvidence(resolution *CapabilityResolution, citations []diagnosis.Citation) *diagnosis.EvidenceAssessment {
	assessment := &diagnosis.EvidenceAssessment{SchemaVersion: evidencePacketSchemaVersion, Status: "not_applicable", CitationCount: len(citations), Reason: "当前能力状态不要求输出诊断证据。"}
	if resolution == nil || resolution.Summary.Status != capability.StatusSupported {
		return assessment
	}
	assessment.CapabilityID = resolution.Summary.CapabilityID
	assessment.RequiredCitationCount = 1
	if len(citations) == 0 {
		assessment.Status = "missing"
		assessment.Reason = "已匹配能力，但本轮没有可校验引用。"
		return assessment
	}
	if citationsConflict(citations) {
		assessment.Status = "conflict"
		assessment.Reason = "同一资料段落出现不同 revision，不能在冲突未解前给出结论。"
		return assessment
	}
	assessment.Status = "sufficient"
	assessment.Reason = "本轮至少有一条可校验引用，满足当前能力的最小证据门。"
	return assessment
}

func citationsConflict(citations []diagnosis.Citation) bool {
	type reference struct {
		document uuid.UUID
		revision uuid.UUID
	}
	seen := make(map[string]reference, len(citations))
	for _, citation := range citations {
		key := strings.ToLower(strings.TrimSpace(citation.Title)) + "\x00" + strings.ToLower(strings.TrimSpace(citation.Section))
		previous, exists := seen[key]
		if exists && (previous.document != citation.DocumentID || previous.revision != citation.RevisionID) {
			return true
		}
		seen[key] = reference{document: citation.DocumentID, revision: citation.RevisionID}
	}
	return false
}
