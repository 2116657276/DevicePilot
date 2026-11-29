package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestEvaluateBlocksPendingCandidateWithoutActivatingIt(t *testing.T) {
	root := t.TempDir()
	raw := []byte("Prusa fixed candidate")
	manifestPath := "data/source-registry/prusa.json"
	rawPath := "raw-materials/prusa/error-codes.yaml"
	writeTestFile(t, root, rawPath, raw)
	writeTestManifest(t, root, manifestPath, map[string]any{
		"source_id":                 "prusa-buddy-error-codes",
		"title":                     "Prusa codes",
		"publisher":                 "Prusa Research",
		"canonical_url":             "https://example.test/prusa",
		"terms_url":                 "https://example.test/license",
		"retrieved_at":              "2026-08-02T12:30:00Z",
		"revision":                  "commit-a47be528d1ceb30c2ed6adc07b9b712de335ab73",
		"license":                   "GPL-3.0-only",
		"allowed_use":               "local candidate",
		"content_sha256":            sha256String(raw),
		"applicable_brands":         []string{"Prusa"},
		"applicable_models":         []string{"MK4"},
		"document_type":             "fault_code",
		"file_media_type":           "text/yaml",
		"language":                  "en",
		"allow_external_processing": false,
		"visibility":                "public",
		"review_status":             "pending",
	})
	report := evaluate(root, gateDataset{
		DatasetVersion: gateDatasetVersion,
		Title:          "test",
		Candidates: []gateCandidate{{
			SourceID: "prusa-buddy-error-codes", Manifest: manifestPath, RawFile: rawPath,
			ExpectedRevision: "commit-a47be528d1ceb30c2ed6adc07b9b712de335ab73", ExpectedLicense: "GPL-3.0-only",
			ExpectedMedia: "text/yaml", ExpectedBrand: "Prusa", ExpectedPublisher: "Prusa Research",
		}},
		IsolationCases: []isolationCase{
			{CaseID: "prusa-mk4", Brand: "Prusa", Model: "MK4", ExpectedSourceID: []string{"prusa-buddy-error-codes"}},
			{CaseID: "creality-excluded", Brand: "Creality", Model: "Ender-3 V2"},
		},
	})
	if report.Ready || report.ActiveIndexAllowed || report.Status != "blocked" {
		t.Fatalf("pending candidate was incorrectly ready: %#v", report)
	}
	if !contains(report.Candidates[0].Blockers, "review_status_not_approved") {
		t.Fatalf("pending review blocker missing: %#v", report.Candidates[0].Blockers)
	}
	if !report.IsolationPassed {
		t.Fatalf("structural brand isolation failed: %#v", report.Isolation)
	}
}

func TestEvaluateApprovedCandidateIsReady(t *testing.T) {
	root := t.TempDir()
	raw := []byte("approved Prusa candidate")
	manifestPath := "data/source-registry/prusa.json"
	rawPath := "raw-materials/prusa/error-codes.yaml"
	writeTestFile(t, root, rawPath, raw)
	writeTestManifest(t, root, manifestPath, map[string]any{
		"source_id":                 "prusa-buddy-error-codes",
		"title":                     "Prusa codes",
		"publisher":                 "Prusa Research",
		"canonical_url":             "https://example.test/prusa",
		"terms_url":                 "https://example.test/license",
		"retrieved_at":              "2026-08-02T12:30:00Z",
		"revision":                  "commit-a47be528d1ceb30c2ed6adc07b9b712de335ab73",
		"license":                   "GPL-3.0-only",
		"allowed_use":               "local indexing and citation",
		"content_sha256":            sha256String(raw),
		"applicable_brands":         []string{"Prusa"},
		"applicable_models":         []string{"MK4"},
		"document_type":             "fault_code",
		"file_media_type":           "text/yaml",
		"language":                  "en",
		"allow_external_processing": false,
		"visibility":                "public",
		"review_status":             "approved",
		"reviewer_id":               "00000000-0000-0000-0000-000000000001",
		"reviewed_at":               "2026-08-03T12:30:00Z",
	})
	report := evaluate(root, gateDataset{
		DatasetVersion: gateDatasetVersion,
		Title:          "test",
		Candidates: []gateCandidate{{
			SourceID: "prusa-buddy-error-codes", Manifest: manifestPath, RawFile: rawPath,
			ExpectedRevision: "commit-a47be528d1ceb30c2ed6adc07b9b712de335ab73", ExpectedLicense: "GPL-3.0-only",
			ExpectedMedia: "text/yaml", ExpectedBrand: "Prusa", ExpectedPublisher: "Prusa Research",
		}},
		IsolationCases: []isolationCase{{CaseID: "prusa-mk4", Brand: "Prusa", Model: "MK4", ExpectedSourceID: []string{"prusa-buddy-error-codes"}}},
	})
	if !report.Ready || !report.ActiveIndexAllowed || report.Status != "ready" {
		t.Fatalf("approved candidate was not ready: %#v", report)
	}
	if !report.Candidates[0].SHA256Match || !report.IsolationPassed {
		t.Fatalf("approved candidate checks incomplete: %#v", report.Candidates[0])
	}
}

func writeTestFile(t *testing.T, root, relative string, content []byte) {
	t.Helper()
	path := filepath.Join(root, relative)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeTestManifest(t *testing.T, root, relative string, value map[string]any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, root, relative, data)
}

func sha256String(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func contains(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}
