package application_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	. "github.com/zhoujianlin/DeviceCopilot/internal/application"
)

func TestRankOfficialPathsKeepsTextAllowlistAndBoundsCandidates(t *testing.T) {
	paths := []string{
		"docs/Config_Reference.md",
		"docs/FAQ.html",
		"docs/temperature_safety.md",
		"config/generic.cfg",
		"config/firmware.bin",
		"forum/thermal.md",
		"README.md",
	}
	result := RankOfficialPaths(paths, []string{"docs/", "config/", "README.md"}, CoverageCaseSearch{Question: "heater temperature safety stop", EvidenceType: "safety_boundary"}, 3)
	if len(result) != 3 {
		t.Fatalf("ranked candidates = %#v", result)
	}
	for _, value := range result {
		if strings.HasSuffix(value, ".html") || strings.HasSuffix(value, ".bin") || strings.HasPrefix(value, "forum/") {
			t.Fatalf("unsafe path returned: %q", value)
		}
	}
	if result[0] != "docs/temperature_safety.md" {
		t.Fatalf("safety path was not ranked first: %#v", result)
	}
}

func TestGitHubOfficialFetcherPinsTreeCommitAndRejectsRedirects(t *testing.T) {
	const commit = "0123456789abcdef0123456789abcdef01234567"
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/repos/example/docs":
			_, _ = w.Write([]byte(`{"default_branch":"main"}`))
		case r.URL.Path == "/repos/example/docs/commits/main":
			_, _ = w.Write([]byte(`{"sha":"` + commit + `"}`))
		case r.URL.Path == "/repos/example/docs/git/trees/"+commit:
			_, _ = w.Write([]byte(`{"tree":[{"path":"docs/thermal.md","type":"blob"},{"path":"docs/wrapper.html","type":"blob"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	raw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/example/docs/"+commit+"/docs/thermal.md" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		_, _ = w.Write([]byte("# Thermal safety\nStop the heater before inspection."))
	}))
	defer raw.Close()

	fetcher, err := NewGitHubOfficialFetcher(GitHubOfficialFetcherOptions{APIBaseURL: api.URL, RawBaseURL: raw.URL, AllowNonOfficialHosts: true})
	if err != nil {
		t.Fatal(err)
	}
	policy, err := ParseOfficialUpstreams([]byte(`{
        "schema_version":"r10.official-upstreams.v1",
        "entries":[{"id":"fixture","repository":"https://github.com/example/docs","terms_url":"https://github.com/example/docs/blob/main/LICENSE","license":"GPL-3.0-only","allowed_path_prefixes":["docs/"],"allowed_media_types":["text/markdown"],"applicable_brands":["Fixture"],"applicable_models":["Printer-1"],"applicable_firmware_families":["marlin"],"auto_local":true}]
    }`))
	if err != nil {
		t.Fatal(err)
	}
	items, err := fetcher.Discover(context.Background(), policy.Entries[0], CoverageCaseSearch{Question: "thermal safety", Brand: "Fixture", Model: "Printer-1", FirmwareFamily: "marlin", EvidenceType: "safety_boundary"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Commit != commit || items[0].Path != "docs/thermal.md" || items[0].MediaType != "text/markdown" {
		t.Fatalf("discovered items = %#v", items)
	}

	redirect := httptest.NewServer(http.RedirectHandler("https://evil.example/escape", http.StatusFound))
	defer redirect.Close()
	redirectFetcher, err := NewGitHubOfficialFetcher(GitHubOfficialFetcherOptions{APIBaseURL: redirect.URL, RawBaseURL: raw.URL, AllowNonOfficialHosts: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := redirectFetcher.Discover(context.Background(), policy.Entries[0], CoverageCaseSearch{Question: "thermal safety"}, 1); !errors.Is(err, ErrOfficialUpstreamRedirect) {
		t.Fatalf("redirect error = %v", err)
	}
}

func TestBuildOfficialCandidateManifestUsesPinnedScopeAndLocalOnlyReview(t *testing.T) {
	policy, err := ParseOfficialUpstreams([]byte(`{
        "schema_version":"r10.official-upstreams.v1",
        "entries":[{"id":"fixture","repository":"https://github.com/example/docs","terms_url":"https://github.com/example/docs/blob/main/LICENSE","license":"GPL-3.0-only","allowed_path_prefixes":["docs/"],"allowed_media_types":["text/markdown"],"applicable_brands":["Fixture"],"applicable_models":["Printer-1"],"applicable_firmware_families":["marlin"],"auto_local":true}]
    }`))
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("# Thermal safety\nStop the heater before inspection.")
	manifest := BuildOfficialCandidateManifest(policy.Entries[0], OfficialCandidateMaterial{Path: "docs/thermal.md", Commit: "0123456789abcdef0123456789abcdef01234567", Content: content, MediaType: "text/markdown"}, CoverageCaseSearch{CaseID: "r10-fixture-01", Brand: "Fixture", Model: "Printer-1", FirmwareFamily: "marlin"}, "run-1", "admin-1", LocalAIReviewerUUID())
	if manifest.AllowExternalProcessing || string(manifest.ReviewStatus) != "approved" || manifest.ReviewerID == nil || *manifest.ReviewerID != LocalAIReviewerUUID() {
		t.Fatalf("manifest review fields = %#v", manifest)
	}
	decision := EvaluateOfficialCandidate(policy, OfficialCandidate{Manifest: manifest, Content: content})
	if decision.Decision != AISourceApprovedLocal || decision.UpstreamID != "fixture" {
		t.Fatalf("candidate decision = %#v", decision)
	}
}
