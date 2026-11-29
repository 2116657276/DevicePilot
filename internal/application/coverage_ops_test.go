package application_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	. "github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/audit"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
)

func TestOfficialUpstreamsPolicyAcceptsOnlyPinnedScopedTextSource(t *testing.T) {
	policy, err := ParseOfficialUpstreams([]byte(`{
        "schema_version": "r10.official-upstreams.v1",
        "entries": [{
            "id": "fixture-upstream",
            "repository": "https://github.com/example/device-docs",
            "terms_url": "https://github.com/example/device-docs/blob/main/LICENSE",
            "license": "GPL-3.0-only",
            "allowed_path_prefixes": ["docs/", "README.md"],
            "allowed_media_types": ["text/markdown", "text/plain"],
            "applicable_brands": ["Fixture"],
            "applicable_models": ["Printer-1"],
            "applicable_firmware_families": ["marlin"],
            "auto_local": true
        }]
    }`))
	if err != nil {
		t.Fatal(err)
	}

	content := []byte("# Thermal safety\nStop and power off before inspection.")
	sum := sha256.Sum256(content)
	manifest := SourceManifest{
		SourceID:                   "fixture-source",
		Title:                      "Fixture safety",
		Publisher:                  "Fixture",
		CanonicalURL:               "https://github.com/example/device-docs/blob/0123456789abcdef0123456789abcdef01234567/docs/thermal.md",
		TermsURL:                   "https://github.com/example/device-docs/blob/0123456789abcdef0123456789abcdef01234567/LICENSE",
		RetrievedAt:                time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC),
		Revision:                   "commit-0123456789abcdef0123456789abcdef01234567",
		License:                    "GPL-3.0-only",
		AllowedUse:                 "local indexing and citation",
		ContentSHA256:              hex.EncodeToString(sum[:]),
		ApplicableBrands:           []string{"Fixture"},
		ApplicableModels:           []string{"Printer-1"},
		ApplicableFirmwareFamilies: []string{"marlin"},
		KnowledgeLayer:             "exact_model",
		DocumentType:               "manual",
		FileMediaType:              "text/markdown",
		Language:                   "en",
		AllowExternalProcessing:    false,
		Visibility:                 "public",
		ReviewStatus:               "approved",
	}

	decision := EvaluateOfficialCandidate(policy, OfficialCandidate{Manifest: manifest, Content: content})
	if decision.Decision != AISourceApprovedLocal || decision.BlockerCode != "" {
		t.Fatalf("candidate decision = %#v", decision)
	}
}

func TestOfficialUpstreamsPolicyRejectsUnsafeCandidateReasons(t *testing.T) {
	policy, err := ParseOfficialUpstreams([]byte(`{
        "schema_version": "r10.official-upstreams.v1",
        "entries": [{
            "id": "fixture-upstream",
            "repository": "https://github.com/example/device-docs",
            "terms_url": "https://github.com/example/device-docs/blob/main/LICENSE",
            "license": "GPL-3.0-only",
            "allowed_path_prefixes": ["docs/"],
            "allowed_media_types": ["text/markdown"],
            "applicable_brands": ["Fixture"],
            "applicable_models": ["Printer-1"],
            "applicable_firmware_families": ["marlin"],
            "auto_local": true
        }]
    }`))
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("<html>not an immutable source</html>")
	sum := sha256.Sum256(content)
	base := SourceManifest{
		SourceID:                   "fixture-source",
		Title:                      "Fixture",
		Publisher:                  "Fixture",
		CanonicalURL:               "https://github.com/example/device-docs/blob/main/docs/thermal.html",
		RetrievedAt:                time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC),
		Revision:                   "main",
		License:                    "GPL-3.0-only",
		AllowedUse:                 "local indexing",
		ContentSHA256:              hex.EncodeToString(sum[:]),
		ApplicableBrands:           []string{"Fixture"},
		ApplicableModels:           []string{"Printer-1"},
		ApplicableFirmwareFamilies: []string{"marlin"},
		DocumentType:               "manual",
		FileMediaType:              "text/html",
		Language:                   "en",
		Visibility:                 "public",
		ReviewStatus:               "approved",
	}

	for _, test := range []struct {
		name   string
		mutate func(*SourceManifest)
		want   string
	}{
		{name: "floating revision", mutate: func(value *SourceManifest) {}, want: "mutable_revision"},
		{name: "external processing", mutate: func(value *SourceManifest) {
			value.Revision = "commit-0123456789abcdef0123456789abcdef01234567"
			value.CanonicalURL = "https://github.com/example/device-docs/blob/0123456789abcdef0123456789abcdef01234567/docs/thermal.md"
			value.FileMediaType = "text/markdown"
			value.AllowExternalProcessing = true
		}, want: "external_processing_requires_human"},
		{name: "html", mutate: func(value *SourceManifest) {
			value.Revision = "commit-0123456789abcdef0123456789abcdef01234567"
			value.CanonicalURL = "https://github.com/example/device-docs/blob/0123456789abcdef0123456789abcdef01234567/docs/thermal.html"
		}, want: "media_type_not_allowed"},
		{name: "off scope", mutate: func(value *SourceManifest) {
			value.Revision = "commit-0123456789abcdef0123456789abcdef01234567"
			value.CanonicalURL = "https://github.com/example/device-docs/blob/0123456789abcdef0123456789abcdef01234567/other/thermal.md"
			value.FileMediaType = "text/markdown"
		}, want: "path_not_allowlisted"},
		{name: "path traversal", mutate: func(value *SourceManifest) {
			value.Revision = "commit-0123456789abcdef0123456789abcdef01234567"
			value.CanonicalURL = "https://github.com/example/device-docs/blob/0123456789abcdef0123456789abcdef01234567/docs/../other/thermal.md"
			value.FileMediaType = "text/markdown"
		}, want: "source_not_allowlisted"},
	} {
		t.Run(test.name, func(t *testing.T) {
			candidate := base
			test.mutate(&candidate)
			decision := EvaluateOfficialCandidate(policy, OfficialCandidate{Manifest: candidate, Content: content})
			if decision.BlockerCode != test.want {
				t.Fatalf("blocker = %q, want %q; decision=%#v", decision.BlockerCode, test.want, decision)
			}
		})
	}
}

func TestOfficialCandidateRequiresTermsPinnedToTheResolvedCommit(t *testing.T) {
	policy, err := ParseOfficialUpstreams([]byte(`{
        "schema_version": "r10.official-upstreams.v1",
        "entries": [{
            "id": "fixture-upstream",
            "repository": "https://github.com/example/device-docs",
            "terms_url": "https://github.com/example/device-docs/blob/main/LICENSE",
            "license": "GPL-3.0-only",
            "allowed_path_prefixes": ["docs/"],
            "allowed_media_types": ["text/markdown"],
            "applicable_brands": ["Fixture"],
            "applicable_models": ["Printer-1"],
            "applicable_firmware_families": ["marlin"],
            "auto_local": true
        }]
    }`))
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("# Thermal safety\nStop and power off before inspection.")
	sum := sha256.Sum256(content)
	base := SourceManifest{
		SourceID: "fixture-source", Title: "Fixture safety", Publisher: "Fixture",
		CanonicalURL: "https://github.com/example/device-docs/blob/0123456789abcdef0123456789abcdef01234567/docs/thermal.md",
		Revision:     "commit-0123456789abcdef0123456789abcdef01234567", License: "GPL-3.0-only",
		AllowedUse: "local indexing and citation", ContentSHA256: hex.EncodeToString(sum[:]),
		ApplicableBrands: []string{"Fixture"}, ApplicableModels: []string{"Printer-1"}, ApplicableFirmwareFamilies: []string{"marlin"},
		KnowledgeLayer: "exact_model", DocumentType: "manual", FileMediaType: "text/markdown", Language: "en", Visibility: "public", ReviewStatus: "approved",
	}

	missingTerms := base
	if decision := EvaluateOfficialCandidate(policy, OfficialCandidate{Manifest: missingTerms, Content: content}); decision.BlockerCode != "terms_missing" {
		t.Fatalf("missing terms blocker = %q, want terms_missing", decision.BlockerCode)
	}

	mutableTerms := base
	mutableTerms.TermsURL = "https://github.com/example/device-docs/blob/main/LICENSE"
	if decision := EvaluateOfficialCandidate(policy, OfficialCandidate{Manifest: mutableTerms, Content: content}); decision.BlockerCode != "terms_not_pinned" {
		t.Fatalf("mutable terms blocker = %q, want terms_not_pinned", decision.BlockerCode)
	}

	queryTerms := base
	queryTerms.TermsURL = "https://github.com/example/device-docs/blob/0123456789abcdef0123456789abcdef01234567/LICENSE?download=1"
	if decision := EvaluateOfficialCandidate(policy, OfficialCandidate{Manifest: queryTerms, Content: content}); decision.BlockerCode != "terms_not_pinned" {
		t.Fatalf("query terms blocker = %q, want terms_not_pinned", decision.BlockerCode)
	}
}

func TestHighRiskCoverageQueueHasStableCasesAndNoQuestionText(t *testing.T) {
	queue := NewHighRiskCoverageQueue([]CoverageGapInput{
		{CaseID: "r10-marlin-02", Brand: "Creality", Model: "Ender-3 V2", FirmwareFamily: "marlin", RiskLevel: "high", EvidenceType: "operation_steps", CandidateCount: 0},
		{CaseID: "r10-voron-06", Brand: "Voron", Model: "V2.4", FirmwareFamily: "klipper", RiskLevel: "high", EvidenceType: "safety_boundary", CandidateCount: 10},
		{CaseID: "r10-marlin-01", Brand: "Creality", Model: "Ender-3 V2", FirmwareFamily: "marlin", RiskLevel: "medium", EvidenceType: "operation_steps", CandidateCount: 1},
	})
	if len(queue.Items) != 2 || queue.TargetCount != 2 {
		t.Fatalf("queue = %#v", queue)
	}
	if queue.Items[0].CaseID != "r10-marlin-02" || queue.Items[0].BlockerCode != "no_allowed_candidate" {
		t.Fatalf("first queue item = %#v", queue.Items[0])
	}
	if queue.Items[1].BlockerCode != "candidate_requires_direct_evidence" {
		t.Fatalf("second queue item = %#v", queue.Items[1])
	}
	if queue.Items[0].Question != "" || queue.Items[0].Excerpt != "" {
		t.Fatalf("queue leaked question or excerpt = %#v", queue.Items[0])
	}
}

func TestHighRiskCoverageCaseSetIsExactlyTheFirstBoundedWave(t *testing.T) {
	want := []string{"r10-klipper-03", "r10-klipper-06", "r10-marlin-02", "r10-marlin-03", "r10-marlin-07", "r10-marlin-09", "r10-marlin-10", "r10-sovol-02", "r10-sovol-07", "r10-sovol-10", "r10-voron-05", "r10-voron-06", "r10-voron-09"}
	for _, caseID := range want {
		if !IsHighRiskCoverageCase(caseID) {
			t.Fatalf("missing high-risk case %s", caseID)
		}
	}
	if IsHighRiskCoverageCase("r10-marlin-01") || len(HighRiskCoverageCaseIDs) != len(want) {
		t.Fatalf("high-risk case set = %#v", HighRiskCoverageCaseIDs)
	}
}

func TestEnsureLocalAIReviewerIsIdempotentAndSeparateFromHumanReviewer(t *testing.T) {
	store := memory.NewStore()
	clock := fixedClock{now: time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC)}
	ids := &incrementingIDs{}
	admin := identity.User{ID: uuid.New(), Email: "admin@example.test", DisplayName: "Admin", Role: identity.RoleAdmin, CreatedAt: clock.now}
	if err := store.CreateUser(context.Background(), admin, "admin-hash", audit.Entry{ID: uuid.New(), ActorID: admin.ID, ActorRole: admin.Role, ObjectType: "user", ObjectID: admin.ID, Action: "test", CreatedAt: clock.now}); err != nil {
		t.Fatal(err)
	}

	first, created, err := EnsureLocalAIReviewer(context.Background(), store, BcryptPasswordHasher{Cost: 4}, admin, clock, ids)
	if err != nil || !created {
		t.Fatalf("first machine reviewer = %#v created=%t err=%v", first, created, err)
	}
	if first.ID != LocalAIReviewerUUID() || first.ID == admin.ID || first.Role != identity.RoleAdmin || first.Email != LocalAIReviewerEmail {
		t.Fatalf("machine reviewer identity = %#v", first)
	}
	if !IsLocalAIReviewer(first) {
		t.Fatal("machine reviewer was not recognized as a machine principal")
	}

	second, created, err := EnsureLocalAIReviewer(context.Background(), store, BcryptPasswordHasher{Cost: 4}, admin, clock, ids)
	if err != nil || created || second.ID != first.ID {
		t.Fatalf("idempotent machine reviewer = %#v created=%t err=%v", second, created, err)
	}

	if _, _, err := EnsureLocalAIReviewer(context.Background(), store, BcryptPasswordHasher{Cost: 4}, identity.User{ID: uuid.New(), Role: identity.RoleCustomer}, clock, ids); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-admin provisioning error = %v", err)
	}
}

func TestLocalAIReviewerCannotCreateAnHTTPLoginSession(t *testing.T) {
	service, store, _ := newTestService(t, fixedAgent{})
	machine := identity.User{ID: LocalAIReviewerUUID(), Email: LocalAIReviewerEmail, DisplayName: LocalAIReviewerDisplayName, Role: identity.RoleAdmin, CreatedAt: time.Now().UTC()}
	if err := store.CreateUser(context.Background(), machine, "hash:machine-secret", audit.Entry{ID: uuid.New(), ActorID: uuid.New(), ActorRole: identity.RoleAdmin, ObjectType: "user", ObjectID: machine.ID, Action: "test", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Login(context.Background(), LoginCommand{Email: machine.Email, Password: "machine-secret"}); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("machine principal login error = %v", err)
	}
}
