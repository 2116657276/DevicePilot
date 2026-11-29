package application

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// AISourceReviewDecision is the bounded outcome of the credential-free local
// source policy. It does not write the database. A later local ingestion still
// goes through the normal Go registration/revision transaction.
type AISourceReviewDecision string

const (
	AISourceApprovedLocal      AISourceReviewDecision = "approved_local"
	AISourceRejectedQuarantine AISourceReviewDecision = "rejected_quarantine"
	AISourceHumanRequired      AISourceReviewDecision = "human_required"
)

type AISourceReview struct {
	Reviewer        string                 `json:"reviewer"`
	Decision        AISourceReviewDecision `json:"decision"`
	RuleVersion     string                 `json:"rule_version"`
	SourceID        string                 `json:"source_id"`
	Revision        string                 `json:"revision"`
	ContentSHA256   string                 `json:"content_sha256"`
	InputSHA256     string                 `json:"input_sha256"`
	LicenseEvidence string                 `json:"license_evidence"`
	Reason          string                 `json:"reason"`
	External        bool                   `json:"allow_external_processing"`
}

const aiSourcePolicyVersion = "source.ai-review.v1"

// ReviewSourceForLocalAI accepts only fixed upstream files with a recognized
// SPDX-style license. HTML wrappers and unclear terms are quarantined. An AI
// decision can never grant external processing; that remains a human-only Go
// governance operation.
func ReviewSourceForLocalAI(manifest SourceManifest, content []byte) AISourceReview {
	hash := sha256.Sum256(content)
	actualHash := hex.EncodeToString(hash[:])
	result := AISourceReview{
		Reviewer:        LocalAIReviewerID,
		RuleVersion:     aiSourcePolicyVersion,
		SourceID:        strings.TrimSpace(manifest.SourceID),
		Revision:        strings.TrimSpace(manifest.Revision),
		ContentSHA256:   strings.ToLower(strings.TrimSpace(manifest.ContentSHA256)),
		InputSHA256:     actualHash,
		LicenseEvidence: strings.TrimSpace(manifest.License),
		External:        manifest.AllowExternalProcessing,
	}
	if result.ContentSHA256 == "" || !strings.EqualFold(result.ContentSHA256, actualHash) {
		result.Decision = AISourceRejectedQuarantine
		result.Reason = "content_hash_mismatch"
		return result
	}
	if manifest.AllowExternalProcessing {
		result.Decision = AISourceHumanRequired
		result.Reason = "external_processing_requires_human_license_review"
		return result
	}
	if strings.EqualFold(strings.TrimSpace(manifest.FileMediaType), "text/html") || strings.HasPrefix(strings.ToLower(strings.TrimSpace(manifest.Revision)), "retrieved-") {
		result.Decision = AISourceRejectedQuarantine
		result.Reason = "html_or_web_wrapper_reuse_scope_unconfirmed"
		return result
	}
	if !recognizedLocalLicense(manifest.License) {
		result.Decision = AISourceRejectedQuarantine
		result.Reason = "license_not_explicitly_recognized_for_local_indexing"
		return result
	}
	if !fixedUpstreamRevision(manifest) {
		result.Decision = AISourceRejectedQuarantine
		result.Reason = "upstream_revision_is_not_immutable"
		return result
	}
	result.Decision = AISourceApprovedLocal
	result.Reason = "fixed_upstream_file_with_explicit_local_license"
	return result
}

func recognizedLocalLicense(value string) bool {
	normalized := strings.ToLower(strings.TrimSpace(value))
	for _, marker := range []string{"cc0-1.0", "mit", "apache-2.0", "gpl-3.0-only", "gpl-3.0-or-later", "cc-by-4.0"} {
		if normalized == marker || strings.Contains(normalized, marker) {
			return true
		}
	}
	return false
}

func fixedUpstreamRevision(manifest SourceManifest) bool {
	revision := strings.ToLower(strings.TrimSpace(manifest.Revision))
	if strings.HasPrefix(revision, "commit-") && len(strings.TrimPrefix(revision, "commit-")) >= 12 {
		return true
	}
	if strings.Contains(strings.ToLower(manifest.CanonicalURL), "github.com/") && !strings.HasPrefix(revision, "retrieved-") && revision != "" {
		return true
	}
	return false
}
