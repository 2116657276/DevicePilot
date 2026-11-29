package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

const gateDatasetVersion = "r7-prusa-gate-v1"

type gateDataset struct {
	DatasetVersion string          `json:"dataset_version"`
	Title          string          `json:"title"`
	Candidates     []gateCandidate `json:"candidates"`
	IsolationCases []isolationCase `json:"isolation_cases"`
}

type gateCandidate struct {
	SourceID          string `json:"source_id"`
	Manifest          string `json:"manifest"`
	RawFile           string `json:"raw_file"`
	ExpectedRevision  string `json:"expected_revision"`
	ExpectedLicense   string `json:"expected_license"`
	ExpectedMedia     string `json:"expected_media_type"`
	ExpectedBrand     string `json:"expected_brand"`
	ExpectedPublisher string `json:"expected_publisher"`
}

type isolationCase struct {
	CaseID           string   `json:"case_id"`
	Brand            string   `json:"brand"`
	Model            string   `json:"model"`
	ExpectedSourceID []string `json:"expected_source_ids"`
}

type gateReport struct {
	SchemaVersion      string            `json:"schema_version"`
	DatasetVersion     string            `json:"dataset_version"`
	CheckedAt          time.Time         `json:"checked_at"`
	Status             string            `json:"status"`
	Ready              bool              `json:"ready"`
	ActiveIndexAllowed bool              `json:"active_index_allowed"`
	CandidateCount     int               `json:"candidate_count"`
	Candidates         []candidateReport `json:"candidates"`
	IsolationPassed    bool              `json:"isolation_passed"`
	Isolation          []isolationReport `json:"isolation"`
	BlockingReasons    []string          `json:"blocking_reasons"`
	ManualActions      []string          `json:"manual_actions"`
}

type candidateReport struct {
	SourceID           string   `json:"source_id"`
	ManifestPath       string   `json:"manifest_path"`
	RawFilePath        string   `json:"raw_file_path"`
	ManifestPresent    bool     `json:"manifest_present"`
	ManifestValid      bool     `json:"manifest_valid"`
	RawFilePresent     bool     `json:"raw_file_present"`
	SHA256Match        bool     `json:"sha256_match"`
	FixedRevision      bool     `json:"fixed_revision"`
	LicenseScopePassed bool     `json:"license_scope_passed"`
	ReviewApproved     bool     `json:"review_approved"`
	BrandScopePassed   bool     `json:"brand_scope_passed"`
	ModelScopePassed   bool     `json:"model_scope_passed"`
	MediaTypePassed    bool     `json:"media_type_passed"`
	IndependentScope   bool     `json:"independent_scope"`
	ReviewStatus       string   `json:"review_status,omitempty"`
	ApplicableBrands   []string `json:"applicable_brands,omitempty"`
	ApplicableModels   []string `json:"applicable_models,omitempty"`
	Blockers           []string `json:"blockers"`
	Eligible           bool     `json:"eligible"`
}

type isolationReport struct {
	CaseID            string   `json:"case_id"`
	Brand             string   `json:"brand"`
	Model             string   `json:"model"`
	ExpectedSourceIDs []string `json:"expected_source_ids"`
	MatchedSourceIDs  []string `json:"matched_source_ids"`
	Passed            bool     `json:"passed"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	datasetPath := flag.String("dataset", "eval/r7/prusa-gate-v1.json", "frozen R7 gate dataset")
	rootPath := flag.String("root", ".", "workspace root for manifest and raw-file paths")
	outputDir := flag.String("output-dir", "", "directory for the generated redacted report")
	requireApproved := flag.Bool("require-approved", false, "return a non-zero status until every candidate is ready")
	flag.Parse()

	dataset, err := loadDataset(*datasetPath)
	if err != nil {
		return err
	}
	root, err := filepath.Abs(*rootPath)
	if err != nil {
		return fmt.Errorf("resolve workspace root: %w", err)
	}
	report := evaluate(root, dataset)

	destination := strings.TrimSpace(*outputDir)
	if destination == "" {
		destination = filepath.Join("eval", "reports", "generated", "r7-gate", time.Now().UTC().Format("20060102T150405Z"))
	}
	if err := writeReport(destination, report); err != nil {
		return err
	}
	fmt.Printf("r7 gate: %s; report=%s\n", report.Status, destination)
	if *requireApproved && !report.Ready {
		return fmt.Errorf("R7 candidates are not ready; report=%s", destination)
	}
	return nil
}

func loadDataset(path string) (gateDataset, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return gateDataset{}, fmt.Errorf("read R7 gate dataset: %w", err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	var dataset gateDataset
	if err := decoder.Decode(&dataset); err != nil {
		return gateDataset{}, fmt.Errorf("decode R7 gate dataset: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return gateDataset{}, errors.New("R7 gate dataset contains trailing JSON")
		}
		return gateDataset{}, fmt.Errorf("decode trailing R7 gate dataset JSON: %w", err)
	}
	if dataset.DatasetVersion != gateDatasetVersion || strings.TrimSpace(dataset.Title) == "" {
		return gateDataset{}, errors.New("R7 gate dataset version or title is invalid")
	}
	if len(dataset.Candidates) == 0 || len(dataset.IsolationCases) == 0 {
		return gateDataset{}, errors.New("R7 gate dataset must contain candidates and isolation cases")
	}
	seenSources := make(map[string]struct{}, len(dataset.Candidates))
	for _, candidate := range dataset.Candidates {
		if strings.TrimSpace(candidate.SourceID) == "" || strings.TrimSpace(candidate.Manifest) == "" || strings.TrimSpace(candidate.RawFile) == "" || strings.TrimSpace(candidate.ExpectedRevision) == "" || strings.TrimSpace(candidate.ExpectedBrand) == "" {
			return gateDataset{}, fmt.Errorf("candidate %q has incomplete fixed paths or scope", candidate.SourceID)
		}
		if _, ok := seenSources[candidate.SourceID]; ok {
			return gateDataset{}, fmt.Errorf("duplicate candidate source_id %q", candidate.SourceID)
		}
		seenSources[candidate.SourceID] = struct{}{}
		if err := validateRelativePath(candidate.Manifest); err != nil {
			return gateDataset{}, fmt.Errorf("candidate %s manifest: %w", candidate.SourceID, err)
		}
		if err := validateRelativePath(candidate.RawFile); err != nil {
			return gateDataset{}, fmt.Errorf("candidate %s raw file: %w", candidate.SourceID, err)
		}
	}
	seenCases := make(map[string]struct{}, len(dataset.IsolationCases))
	for _, sample := range dataset.IsolationCases {
		if strings.TrimSpace(sample.CaseID) == "" || strings.TrimSpace(sample.Brand) == "" || strings.TrimSpace(sample.Model) == "" {
			return gateDataset{}, errors.New("R7 isolation case has incomplete brand/model scope")
		}
		if _, ok := seenCases[sample.CaseID]; ok {
			return gateDataset{}, fmt.Errorf("duplicate R7 isolation case %q", sample.CaseID)
		}
		seenCases[sample.CaseID] = struct{}{}
		for _, sourceID := range sample.ExpectedSourceID {
			if _, ok := seenSources[sourceID]; !ok {
				return gateDataset{}, fmt.Errorf("isolation case %s references unknown source %q", sample.CaseID, sourceID)
			}
		}
	}
	return dataset, nil
}

func evaluate(root string, dataset gateDataset) gateReport {
	report := gateReport{
		SchemaVersion:  "r7.gate.v1",
		DatasetVersion: dataset.DatasetVersion,
		CheckedAt:      time.Now().UTC(),
		CandidateCount: len(dataset.Candidates),
		Candidates:     make([]candidateReport, 0, len(dataset.Candidates)),
		Isolation:      make([]isolationReport, 0, len(dataset.IsolationCases)),
	}
	for _, candidate := range dataset.Candidates {
		checked := evaluateCandidate(root, candidate)
		report.Candidates = append(report.Candidates, checked)
		if !checked.Eligible {
			for _, blocker := range checked.Blockers {
				report.BlockingReasons = appendUnique(report.BlockingReasons, candidate.SourceID+":"+blocker)
			}
		}
	}
	for _, sample := range dataset.IsolationCases {
		matched := make([]string, 0, len(report.Candidates))
		for index, candidate := range report.Candidates {
			if matchesScope(candidate, sample.Brand, sample.Model) {
				matched = append(matched, report.Candidates[index].SourceID)
			}
		}
		sort.Strings(matched)
		expected := append([]string(nil), sample.ExpectedSourceID...)
		sort.Strings(expected)
		passed := equalStrings(expected, matched)
		report.Isolation = append(report.Isolation, isolationReport{CaseID: sample.CaseID, Brand: sample.Brand, Model: sample.Model, ExpectedSourceIDs: expected, MatchedSourceIDs: matched, Passed: passed})
		if !passed {
			report.BlockingReasons = appendUnique(report.BlockingReasons, "isolation:"+sample.CaseID)
		}
	}
	report.IsolationPassed = len(report.Isolation) > 0 && allIsolationPassed(report.Isolation)
	report.Ready = len(report.Candidates) > 0 && allCandidatesEligible(report.Candidates) && report.IsolationPassed
	report.ActiveIndexAllowed = report.Ready
	if report.Ready {
		report.Status = "ready"
	} else {
		report.Status = "blocked"
		report.ManualActions = manualActions(report)
	}
	return report
}

func evaluateCandidate(root string, expected gateCandidate) candidateReport {
	report := candidateReport{SourceID: expected.SourceID, ManifestPath: expected.Manifest, RawFilePath: expected.RawFile, Blockers: []string{}}
	manifestPath, err := safeJoin(root, expected.Manifest)
	if err != nil {
		report.Blockers = append(report.Blockers, "manifest_path_invalid")
		return report
	}
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		if os.IsNotExist(err) {
			report.Blockers = append(report.Blockers, "manifest_missing")
		} else {
			report.Blockers = append(report.Blockers, "manifest_unreadable")
		}
		return report
	}
	report.ManifestPresent = true
	manifest, err := application.ParseSourceManifest(data)
	if err != nil {
		report.Blockers = append(report.Blockers, "manifest_invalid")
		return report
	}
	report.ManifestValid = true
	report.ReviewStatus = string(manifest.ReviewStatus)
	report.ApplicableBrands = append([]string(nil), manifest.ApplicableBrands...)
	report.ApplicableModels = append([]string(nil), manifest.ApplicableModels...)
	if manifest.SourceID != expected.SourceID {
		report.Blockers = append(report.Blockers, "source_id_mismatch")
	}
	if expected.ExpectedPublisher != "" && manifest.Publisher != expected.ExpectedPublisher {
		report.Blockers = append(report.Blockers, "publisher_mismatch")
	}
	report.FixedRevision = manifest.Revision == expected.ExpectedRevision && !isFloatingRevision(manifest.Revision)
	if !report.FixedRevision {
		report.Blockers = append(report.Blockers, "revision_not_fixed")
	}
	report.LicenseScopePassed = strings.TrimSpace(manifest.License) != "" && !unreviewedLicense(manifest.License) && (expected.ExpectedLicense == "" || manifest.License == expected.ExpectedLicense)
	if !report.LicenseScopePassed {
		report.Blockers = append(report.Blockers, "license_not_approved")
	}
	report.ReviewApproved = manifest.ReviewStatus == knowledge.ReviewApproved && manifest.ReviewerID != nil && manifest.ReviewedAt != nil
	if !report.ReviewApproved {
		report.Blockers = append(report.Blockers, "review_status_not_approved")
	}
	report.BrandScopePassed = exactScopeValue(manifest.ApplicableBrands, expected.ExpectedBrand)
	if !report.BrandScopePassed {
		report.Blockers = append(report.Blockers, "brand_scope_mismatch")
	}
	report.ModelScopePassed = len(manifest.ApplicableModels) > 0
	if !report.ModelScopePassed {
		report.Blockers = append(report.Blockers, "model_scope_missing")
	}
	report.MediaTypePassed = expected.ExpectedMedia == "" || manifest.FileMediaType == expected.ExpectedMedia
	if !report.MediaTypePassed {
		report.Blockers = append(report.Blockers, "media_type_mismatch")
	}
	report.IndependentScope = report.BrandScopePassed && !containsScopeValue(manifest.ApplicableBrands, "Creality") && !containsScopeValue(manifest.ApplicableModels, "Ender-3 V2")
	if !report.IndependentScope {
		report.Blockers = append(report.Blockers, "cross_brand_scope")
	}

	rawPath, err := safeJoin(root, expected.RawFile)
	if err != nil {
		report.Blockers = append(report.Blockers, "raw_path_invalid")
	} else if raw, readErr := os.ReadFile(rawPath); readErr != nil {
		if os.IsNotExist(readErr) {
			report.Blockers = append(report.Blockers, "raw_file_missing")
		} else {
			report.Blockers = append(report.Blockers, "raw_file_unreadable")
		}
	} else {
		report.RawFilePresent = true
		sum := sha256.Sum256(raw)
		report.SHA256Match = strings.EqualFold(hex.EncodeToString(sum[:]), manifest.ContentSHA256)
		if !report.SHA256Match {
			report.Blockers = append(report.Blockers, "sha256_mismatch")
		}
	}
	report.Eligible = len(report.Blockers) == 0
	return report
}

func matchesScope(candidate candidateReport, brand, model string) bool {
	if !candidate.IndependentScope || !exactScopeValue(candidate.ApplicableBrands, brand) {
		return false
	}
	return containsScopeValue(candidate.ApplicableModels, model)
}

func manualActions(report gateReport) []string {
	actions := []string{}
	for _, candidate := range report.Candidates {
		for _, blocker := range candidate.Blockers {
			switch blocker {
			case "review_status_not_approved":
				actions = appendUnique(actions, "由人工审核人确认 reviewer_id、reviewed_at 和 review_status=approved")
			case "license_not_approved":
				actions = appendUnique(actions, "确认每份候选资料的许可证、terms URL 和允许用途")
			case "raw_file_missing":
				actions = appendUnique(actions, "按固定 revision 放置本地原始文件并重新校验 SHA-256")
			}
		}
	}
	if !report.IsolationPassed {
		actions = appendUnique(actions, "先修正 Prusa/Creality 品牌和型号隔离测试，再允许独立索引")
	}
	return actions
}

func writeReport(outputDir string, report gateReport) error {
	if err := os.MkdirAll(outputDir, 0o700); err != nil {
		return fmt.Errorf("create R7 report directory: %w", err)
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("encode R7 report: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outputDir, "report.json"), append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write R7 report: %w", err)
	}
	return nil
}

func validateRelativePath(value string) error {
	if filepath.IsAbs(value) || filepath.Clean(value) == "." || strings.HasPrefix(filepath.Clean(value), ".."+string(filepath.Separator)) || filepath.Clean(value) == ".." {
		return errors.New("path must remain inside the workspace")
	}
	return nil
}

func safeJoin(root, value string) (string, error) {
	if err := validateRelativePath(value); err != nil {
		return "", err
	}
	return filepath.Join(root, filepath.Clean(value)), nil
}

func isFloatingRevision(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "latest", "main", "master", "head":
		return true
	default:
		return false
	}
}

func unreviewedLicense(value string) bool {
	lower := strings.ToLower(strings.TrimSpace(value))
	return lower == "license review required" || strings.Contains(lower, "unknown") || strings.Contains(lower, "verify") || strings.Contains(lower, "required")
}

func exactScopeValue(values []string, expected string) bool {
	if len(values) != 1 {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(values[0]), strings.TrimSpace(expected))
}

func containsScopeValue(values []string, expected string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(expected)) {
			return true
		}
	}
	return false
}

func allCandidatesEligible(values []candidateReport) bool {
	for _, value := range values {
		if !value.Eligible {
			return false
		}
	}
	return true
}

func allIsolationPassed(values []isolationReport) bool {
	for _, value := range values {
		if !value.Passed {
			return false
		}
	}
	return true
}

func equalStrings(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func appendUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}
