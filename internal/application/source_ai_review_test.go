package application_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	. "github.com/zhoujianlin/DeviceCopilot/internal/application"
)

func TestReviewSourceForLocalAIAutoApprovesFixedLicensedFile(t *testing.T) {
	content := []byte("# fixed upstream README")
	sum := sha256.Sum256(content)
	manifest := SourceManifest{SourceID: "rrf-readme", Revision: "commit-bef2faf7dc7d", CanonicalURL: "https://github.com/Duet3D/RRF-machine-config-files/blob/bef2/README.md", License: "CC0-1.0", ContentSHA256: hex.EncodeToString(sum[:]), FileMediaType: "text/markdown", AllowExternalProcessing: false}
	decision := ReviewSourceForLocalAI(manifest, content)
	if decision.Decision != AISourceApprovedLocal || decision.Reviewer != LocalAIReviewerID || decision.Reason == "" {
		t.Fatalf("fixed licensed source was not auto-approved: %#v", decision)
	}
}

func TestReviewSourceForLocalAIQuarantinesHTMLAndUnknownLicense(t *testing.T) {
	content := []byte("<html>snapshot</html>")
	sum := sha256.Sum256(content)
	manifest := SourceManifest{SourceID: "rrf-html", Revision: "retrieved-2026-08-08", CanonicalURL: "https://example.test/page", License: "site terms review required", ContentSHA256: hex.EncodeToString(sum[:]), FileMediaType: "text/html"}
	decision := ReviewSourceForLocalAI(manifest, content)
	if decision.Decision != AISourceRejectedQuarantine || decision.Reason != "html_or_web_wrapper_reuse_scope_unconfirmed" {
		t.Fatalf("HTML candidate was not quarantined: %#v", decision)
	}
}

func TestReviewSourceForLocalAIRequiresHumanForExternalProcessing(t *testing.T) {
	content := []byte("# upstream")
	sum := sha256.Sum256(content)
	manifest := SourceManifest{SourceID: "external", Revision: "commit-1234567890ab", CanonicalURL: "https://github.com/example/repo/blob/1234/README.md", License: "MIT", ContentSHA256: hex.EncodeToString(sum[:]), FileMediaType: "text/markdown", AllowExternalProcessing: true}
	decision := ReviewSourceForLocalAI(manifest, content)
	if decision.Decision != AISourceHumanRequired || decision.Reason != "external_processing_requires_human_license_review" {
		t.Fatalf("AI reviewer granted external processing: %#v", decision)
	}
}
