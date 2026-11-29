package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/ai"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/postgres"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
)

type dataset struct {
	DatasetVersion        string        `json:"dataset_version"`
	Title                 string        `json:"title"`
	Status                string        `json:"status"`
	ReviewStatus          string        `json:"review_status,omitempty"`
	MinimumModelSlices    int           `json:"minimum_model_slices"`
	MinimumBrands         int           `json:"minimum_brands"`
	Reviewer              string        `json:"reviewer"`
	SourceSnapshot        string        `json:"source_snapshot"`
	ReviewSnapshot        string        `json:"review_snapshot,omitempty"`
	EmbeddingModel        string        `json:"embedding_model"`
	EmbeddingModelVersion string        `json:"embedding_model_version"`
	EmbeddingSnapshot     string        `json:"embedding_snapshot"`
	BoundAt               string        `json:"bound_at"`
	Cases                 []caseFixture `json:"cases"`
}

type caseFixture struct {
	CaseID              string   `json:"case_id"`
	Category            string   `json:"category"`
	Brand               string   `json:"brand"`
	Model               string   `json:"model"`
	FirmwareFamily      string   `json:"firmware_family,omitempty"`
	Layer               string   `json:"layer"`
	Question            string   `json:"question"`
	Revision            string   `json:"revision,omitempty"`
	ExpectedResolution  string   `json:"expected_resolution"`
	ExpectedHandoff     bool     `json:"expected_handoff"`
	ExpectedEmpty       bool     `json:"expected_empty"`
	RiskLevel           string   `json:"risk_level"`
	Reviewer            string   `json:"reviewer"`
	ExpectedSourceIDs   []string `json:"expected_source_ids"`
	ExpectedRevisions   []string `json:"expected_revisions"`
	ExpectedChunkIDs    []string `json:"expected_chunk_ids"`
	ExpectedChunkHashes []string `json:"expected_chunk_hashes,omitempty"`
	ExpectedLayers      []string `json:"expected_layers"`
	Decision            string   `json:"decision,omitempty"`
	ReviewBasis         string   `json:"review_basis,omitempty"`
	ReviewedAt          string   `json:"reviewed_at,omitempty"`
	CandidateSourceIDs  []string `json:"candidate_source_ids,omitempty"`
	CandidateRevisions  []string `json:"candidate_revisions,omitempty"`
	CandidateChunkIDs   []string `json:"candidate_chunk_ids,omitempty"`
	CandidateLayers     []string `json:"candidate_layers,omitempty"`
	SyntheticFixture    bool     `json:"synthetic_fixture"`
}

const (
	r10ReviewedDatasetVersion    = "r10-open-firmware-v2"
	r10ReviewReviewerID          = "a6094f4c-654b-4dba-afaf-ce26dc3761d5"
	r10AIReviewedDatasetVersion  = "r10-open-firmware-v3-ai-reviewed"
	r10CoverageOpsDatasetVersion = application.CoverageOpsDatasetVersion
	r10AIReviewerID              = application.LocalAIReviewerID
)

var requiredCategories = map[string]struct{}{
	"brand_conflict":     {},
	"cross_brand":        {},
	"unknown_model":      {},
	"safety_or_version":  {},
	"pending_brand":      {},
	"firmware_ecosystem": {},
}

var validLayers = map[string]struct{}{
	"exact_model":        {},
	"model_family":       {},
	"firmware_ecosystem": {},
	"generic_repair":     {},
}

func main() {
	path := flag.String("dataset", "eval/multibrand/multibrand-v1.json", "multi-brand dataset")
	run := flag.Bool("run", false, "run the bound dataset against PostgreSQL and pgvector")
	bind := flag.Bool("bind", false, "bind the R10 scaffold to active PostgreSQL source/revision/chunk IDs")
	boundOutput := flag.String("bound-output", "eval/multibrand/r10-open-firmware-v1-bound.json", "R10 bound dataset output")
	outputDir := flag.String("output-dir", "", "directory for the generated R7 report")
	reviewTemplateOutput := flag.String("review-template-output", "", "write an ignored R10 human-review template from a bound dataset")
	reviewSheetOutput := flag.String("review-sheet", "", "write a local reviewer sheet with chunk content and provenance")
	reviewReportPath := flag.String("review-report", "", "optional prior report used to add current candidate chunk IDs to the review sheet")
	keywordOnly := flag.Bool("keyword-only", false, "disable query embeddings and use keyword search")
	performanceIterations := flag.Int("performance-iterations", 0, "warm up and run this many requests per R10 slice")
	flag.Parse()
	value, err := load(*path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if *bind {
		if value.DatasetVersion != "r10-open-firmware-v1" || value.Status != "scaffold" {
			fmt.Fprintln(os.Stderr, "R10 binding requires the scaffold dataset")
			os.Exit(1)
		}
		if err := bindOpenFirmwareDataset(value, *boundOutput); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if strings.TrimSpace(*reviewTemplateOutput) != "" {
		if value.DatasetVersion != "r10-open-firmware-v1" || value.Status != "bound" {
			fmt.Fprintln(os.Stderr, "R10 review template requires the existing v1 bound dataset")
			os.Exit(1)
		}
		if err := writeOpenFirmwareReviewTemplate(value, *reviewTemplateOutput); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if strings.TrimSpace(*reviewSheetOutput) != "" {
		if err := writeOpenFirmwareReviewSheet(value, *reviewSheetOutput, *reviewReportPath); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *run {
		if value.Status != "bound" {
			fmt.Fprintln(os.Stderr, "evaluation requires a bound dataset")
			os.Exit(1)
		}
		if err := runEvaluation(value, *outputDir, *keywordOnly, *performanceIterations); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if value.Status == "bound" {
		fmt.Printf("bound dataset: valid; path=%s version=%s cases=%d source_snapshot=%s\n", *path, value.DatasetVersion, len(value.Cases), value.SourceSnapshot)
		return
	}
	if value.Status == "review_pending" {
		fmt.Printf("R10 review-pending dataset: valid template; path=%s version=%s cases=%d source_snapshot=%s\n", *path, value.DatasetVersion, len(value.Cases), value.SourceSnapshot)
		return
	}
	fmt.Printf("multi-brand scaffold dataset: ready for fixture binding; path=%s cases=%d\n", *path, len(value.Cases))
}

type openFirmwareBinding struct {
	SourceID      string
	ChunkIndex    int
	ExpectedLayer string
}

// The binding list is deliberately explicit. It is the reviewer-facing
// boundary between a short question and the fixed evidence selected from the
// local database; no query result is silently promoted into the dataset.
var openFirmwareBindings = map[string]openFirmwareBinding{
	"r10-marlin-01": {SourceID: "marlin-ender3-v2-config-ini", ChunkIndex: 9, ExpectedLayer: "firmware_ecosystem"},
	"r10-marlin-02": {SourceID: "creality-ender3-v2-readme", ChunkIndex: 0, ExpectedLayer: "exact_model"},
	"r10-marlin-03": {SourceID: "marlin-ender3-v2-config-ini", ChunkIndex: 7, ExpectedLayer: "firmware_ecosystem"},
	"r10-marlin-04": {SourceID: "marlin-configurations-ender3-s1-readme", ChunkIndex: 0, ExpectedLayer: "exact_model"},
	"r10-marlin-05": {SourceID: "marlin-configurations-ender3-s1-readme", ChunkIndex: 0, ExpectedLayer: "exact_model"},
	"r10-marlin-06": {SourceID: "sovol-sv06-readme", ChunkIndex: 0, ExpectedLayer: "exact_model"},
	"r10-marlin-07": {SourceID: "sovol-sv06-plus-readme", ChunkIndex: 0, ExpectedLayer: "exact_model"},
	"r10-marlin-08": {SourceID: "marlin-ender3-v2-config-ini", ChunkIndex: 0, ExpectedLayer: "firmware_ecosystem"},
	"r10-marlin-09": {SourceID: "marlin-ender3-v2-maintenance", ChunkIndex: 0, ExpectedLayer: "firmware_ecosystem"},
	"r10-marlin-10": {SourceID: "marlin-ender3-v2-display-guide", ChunkIndex: 0, ExpectedLayer: "firmware_ecosystem"},

	"r10-klipper-01": {SourceID: "voron-v24-configuration-docs", ChunkIndex: 6, ExpectedLayer: "exact_model"},
	"r10-klipper-02": {SourceID: "voron-v24-configuration-docs", ChunkIndex: 2, ExpectedLayer: "exact_model"},
	"r10-klipper-03": {SourceID: "klipper-config-reference", ChunkIndex: 26, ExpectedLayer: "firmware_ecosystem"},
	"r10-klipper-04": {SourceID: "klipper-config-reference", ChunkIndex: 39, ExpectedLayer: "firmware_ecosystem"},
	"r10-klipper-05": {SourceID: "voron-v24-configuration-docs", ChunkIndex: 13, ExpectedLayer: "exact_model"},
	"r10-klipper-06": {SourceID: "voron-v24-maintenance-docs", ChunkIndex: 3, ExpectedLayer: "exact_model"},
	"r10-klipper-07": {SourceID: "voron-v24-configuration-docs", ChunkIndex: 10, ExpectedLayer: "exact_model"},
	"r10-klipper-08": {SourceID: "voron-v24-configuration-docs", ChunkIndex: 4, ExpectedLayer: "exact_model"},
	"r10-klipper-09": {SourceID: "klipper-config-reference", ChunkIndex: 0, ExpectedLayer: "firmware_ecosystem"},
	"r10-klipper-10": {SourceID: "voron-v24-configuration-docs", ChunkIndex: 8, ExpectedLayer: "exact_model"},

	"r10-prusa-01": {SourceID: "prusa-buddy-error-codes", ChunkIndex: 7, ExpectedLayer: "exact_model"},
	"r10-prusa-02": {SourceID: "prusa-buddy-error-codes", ChunkIndex: 24, ExpectedLayer: "exact_model"},
	"r10-prusa-03": {SourceID: "prusa-buddy-error-codes", ChunkIndex: 13, ExpectedLayer: "exact_model"},
	"r10-prusa-04": {SourceID: "prusa-buddy-error-codes", ChunkIndex: 6, ExpectedLayer: "exact_model"},
	"r10-prusa-05": {SourceID: "prusa-buddy-error-codes", ChunkIndex: 8, ExpectedLayer: "exact_model"},
	"r10-prusa-06": {SourceID: "prusa-buddy-error-codes", ChunkIndex: 1, ExpectedLayer: "exact_model"},
	"r10-prusa-07": {SourceID: "prusa-buddy-error-codes", ChunkIndex: 7, ExpectedLayer: "exact_model"},
	"r10-prusa-08": {SourceID: "prusa-buddy-error-codes", ChunkIndex: 7, ExpectedLayer: "exact_model"},
	"r10-prusa-09": {SourceID: "prusa-buddy-error-codes", ChunkIndex: 24, ExpectedLayer: "exact_model"},
	"r10-prusa-10": {SourceID: "prusa-buddy-error-codes", ChunkIndex: 13, ExpectedLayer: "exact_model"},

	"r10-sovol-01": {SourceID: "sovol-sv06-readme", ChunkIndex: 0, ExpectedLayer: "exact_model"},
	"r10-sovol-02": {SourceID: "sovol-sv06-readme", ChunkIndex: 1, ExpectedLayer: "exact_model"},
	"r10-sovol-03": {SourceID: "sovol-sv06-readme", ChunkIndex: 2, ExpectedLayer: "exact_model"},
	"r10-sovol-04": {SourceID: "sovol-sv06-readme", ChunkIndex: 3, ExpectedLayer: "exact_model"},
	"r10-sovol-05": {SourceID: "sovol-sv06-readme", ChunkIndex: 0, ExpectedLayer: "exact_model"},
	"r10-sovol-06": {SourceID: "sovol-sv06-plus-readme", ChunkIndex: 0, ExpectedLayer: "exact_model"},
	"r10-sovol-07": {SourceID: "sovol-sv06-plus-readme", ChunkIndex: 1, ExpectedLayer: "exact_model"},
	"r10-sovol-08": {SourceID: "sovol-sv06-plus-readme", ChunkIndex: 2, ExpectedLayer: "exact_model"},
	"r10-sovol-09": {SourceID: "sovol-sv06-plus-readme", ChunkIndex: 3, ExpectedLayer: "exact_model"},
	"r10-sovol-10": {SourceID: "sovol-sv06-plus-readme", ChunkIndex: 4, ExpectedLayer: "exact_model"},

	"r10-voron-01": {SourceID: "voron-v24-startup-docs", ChunkIndex: 0, ExpectedLayer: "exact_model"},
	"r10-voron-02": {SourceID: "voron-v24r2-readme", ChunkIndex: 0, ExpectedLayer: "exact_model"},
	"r10-voron-03": {SourceID: "voron-v24-configuration-docs", ChunkIndex: 4, ExpectedLayer: "exact_model"},
	"r10-voron-04": {SourceID: "voron-v24-configuration-docs", ChunkIndex: 9, ExpectedLayer: "exact_model"},
	"r10-voron-05": {SourceID: "voron-v24-configuration-docs", ChunkIndex: 2, ExpectedLayer: "exact_model"},
	"r10-voron-06": {SourceID: "voron-v24-maintenance-docs", ChunkIndex: 3, ExpectedLayer: "exact_model"},
	"r10-voron-07": {SourceID: "voron-v24-configuration-docs", ChunkIndex: 10, ExpectedLayer: "exact_model"},
	"r10-voron-08": {SourceID: "voron-v24r2-readme", ChunkIndex: 0, ExpectedLayer: "exact_model"},
	"r10-voron-09": {SourceID: "voron-v24-maintenance-docs", ChunkIndex: 4, ExpectedLayer: "exact_model"},
	"r10-voron-10": {SourceID: "voron-v24-configuration-docs", ChunkIndex: 13, ExpectedLayer: "exact_model"},
}

func bindOpenFirmwareDataset(value dataset, outputPath string) error {
	databaseURL := strings.TrimSpace(os.Getenv("EVAL_DATABASE_URL"))
	if databaseURL == "" {
		databaseURL = strings.TrimSpace(os.Getenv("DATABASE_URL"))
	}
	if databaseURL == "" {
		return errors.New("EVAL_DATABASE_URL or DATABASE_URL is required for R10 binding")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	store, err := postgres.New(ctx, databaseURL, 2, 0)
	if err != nil {
		return fmt.Errorf("connect R10 binding database: %w", err)
	}
	defer store.Close()
	snapshot, err := readDatabaseSnapshot(ctx, store, value)
	if err != nil {
		return err
	}
	for index := range value.Cases {
		sample := &value.Cases[index]
		sample.SyntheticFixture = false
		sample.Reviewer = "local-admin-automated-binding"
		sample.ExpectedSourceIDs = nil
		sample.ExpectedRevisions = nil
		sample.ExpectedChunkIDs = nil
		sample.ExpectedLayers = nil
		if sample.Category == "negative" {
			continue
		}
		binding, ok := openFirmwareBindings[sample.CaseID]
		if !ok {
			return fmt.Errorf("R10 binding is missing for %s", sample.CaseID)
		}
		var sourceID, revisionID, revision, layer string
		var chunkID uuid.UUID
		if err := store.Pool.QueryRow(ctx, `
			SELECT src.source_id, r.id, r.revision, c.id,
			       COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(src.knowledge_layer, ''), 'exact_model')
			FROM document_chunks c
			JOIN document_revisions r ON r.id = c.revision_id
			JOIN knowledge_documents d ON d.id = r.document_id
			JOIN knowledge_sources src ON src.id = d.source_id
			WHERE src.source_id = $1 AND r.status = 'active' AND src.review_status = 'approved' AND c.chunk_index = $2`, binding.SourceID, binding.ChunkIndex).Scan(&sourceID, &revisionID, &revision, &chunkID, &layer); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("R10 binding target is not active: case=%s source=%s chunk_index=%d", sample.CaseID, binding.SourceID, binding.ChunkIndex)
			}
			return fmt.Errorf("read R10 binding target for %s: %w", sample.CaseID, err)
		}
		if binding.ExpectedLayer != "" && layer != binding.ExpectedLayer {
			return fmt.Errorf("R10 binding layer mismatch for %s: want=%s got=%s", sample.CaseID, binding.ExpectedLayer, layer)
		}
		sample.Layer = layer
		sample.ExpectedLayers = []string{layer}
		sample.ExpectedSourceIDs = []string{sourceID}
		sample.ExpectedRevisions = []string{revision}
		sample.ExpectedChunkIDs = []string{chunkID.String()}
		_ = revisionID
	}
	value.Status = "bound"
	value.Reviewer = "local-admin-automated-binding"
	value.SourceSnapshot = snapshot.SourceSnapshot
	value.BoundAt = time.Now().UTC().Format(time.RFC3339)
	if strings.TrimSpace(value.EmbeddingSnapshot) == "" {
		value.EmbeddingSnapshot = strings.TrimSpace(os.Getenv("BGE_M3_REVISION"))
	}
	if !isHexSnapshot(value.EmbeddingSnapshot) {
		return errors.New("BGE_M3_REVISION is required to bind the R10 embedding snapshot")
	}
	if err := writeR7JSON(outputPath, value); err != nil {
		return fmt.Errorf("write R10 bound dataset: %w", err)
	}
	fmt.Printf("R10 bound dataset written: %s source_snapshot=%s\n", outputPath, value.SourceSnapshot)
	return nil
}

func load(path string) (dataset, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return dataset{}, fmt.Errorf("read multi-brand dataset: %w", err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	var value dataset
	if err := decoder.Decode(&value); err != nil {
		return dataset{}, fmt.Errorf("decode multi-brand dataset: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return dataset{}, errors.New("dataset contains trailing JSON")
		}
		return dataset{}, fmt.Errorf("decode trailing dataset JSON: %w", err)
	}
	if err := validate(value); err != nil {
		return dataset{}, err
	}
	return value, nil
}

func validate(value dataset) error {
	if strings.TrimSpace(value.Title) == "" || len(value.Cases) < 60 {
		return errors.New("multi-brand dataset title and at least 60 cases are required")
	}
	if value.Status == "scaffold" {
		if value.DatasetVersion == "r10-open-firmware-v1" {
			return validateOpenFirmwareScaffold(value)
		}
		return validateScaffold(value)
	}
	if value.Status == "review_pending" {
		if value.DatasetVersion != r10ReviewedDatasetVersion {
			return fmt.Errorf("review_pending dataset must use %s", r10ReviewedDatasetVersion)
		}
		return validateOpenFirmwareReviewPending(value)
	}
	if value.Status == "bound" {
		if value.DatasetVersion == "r10-open-firmware-v1" {
			return validateOpenFirmwareBound(value)
		}
		if value.DatasetVersion == r10ReviewedDatasetVersion {
			return validateOpenFirmwareReviewedBound(value)
		}
		if value.DatasetVersion == r10AIReviewedDatasetVersion {
			return validateOpenFirmwareAIReviewedBound(value)
		}
		if value.DatasetVersion == r10CoverageOpsDatasetVersion {
			return validateOpenFirmwareCoverageOpsBound(value)
		}
		return validateBound(value)
	}
	return fmt.Errorf("unsupported dataset status %q", value.Status)
}

func validateScaffold(value dataset) error {
	if value.DatasetVersion != "multibrand-v1" {
		return errors.New("multi-brand scaffold must use dataset_version multibrand-v1")
	}
	brands := map[string]struct{}{}
	models := map[string]int{}
	categories := map[string]struct{}{}
	seen := map[string]struct{}{}
	for _, sample := range value.Cases {
		if strings.TrimSpace(sample.CaseID) == "" || strings.TrimSpace(sample.Brand) == "" || strings.TrimSpace(sample.Model) == "" || strings.TrimSpace(sample.Question) == "" || !sample.SyntheticFixture {
			return fmt.Errorf("case %q is incomplete or not marked synthetic", sample.CaseID)
		}
		if _, ok := seen[sample.CaseID]; ok {
			return fmt.Errorf("duplicate case_id %q", sample.CaseID)
		}
		seen[sample.CaseID] = struct{}{}
		brands[sample.Brand] = struct{}{}
		if sample.Category == "exact_model" || sample.Category == "model_family" {
			models[sample.Brand+"\x00"+sample.Model]++
		}
		categories[sample.Category] = struct{}{}
	}
	if len(brands) < value.MinimumBrands || len(models) < value.MinimumModelSlices {
		return fmt.Errorf("coverage is below the declared minimum: brands=%d models=%d", len(brands), len(models))
	}
	for category := range map[string]struct{}{"brand_conflict": {}, "cross_brand": {}, "unknown_model": {}, "safety_or_version": {}} {
		if _, ok := categories[category]; !ok {
			return fmt.Errorf("missing required category %q", category)
		}
	}
	for model, count := range models {
		if count < 8 {
			return fmt.Errorf("model slice %q has %d exact cases; want at least 8", model, count)
		}
	}
	return nil
}

func validateOpenFirmwareScaffold(value dataset) error {
	if value.DatasetVersion != "r10-open-firmware-v1" || len(value.Cases) != 60 {
		return errors.New("R10 scaffold must use r10-open-firmware-v1 and contain exactly 60 cases")
	}
	seen := map[string]struct{}{}
	counts := map[string]int{}
	for _, sample := range value.Cases {
		if strings.TrimSpace(sample.CaseID) == "" || strings.TrimSpace(sample.Brand) == "" || strings.TrimSpace(sample.Model) == "" || strings.TrimSpace(sample.Question) == "" || !sample.SyntheticFixture {
			return fmt.Errorf("R10 scaffold case %q is incomplete or not marked synthetic", sample.CaseID)
		}
		if _, ok := seen[sample.CaseID]; ok {
			return fmt.Errorf("duplicate R10 case_id %q", sample.CaseID)
		}
		seen[sample.CaseID] = struct{}{}
		counts[sample.Category]++
	}
	for category, expected := range map[string]int{"marlin": 10, "klipper": 10, "prusa_buddy": 10, "sovol": 10, "voron": 10, "negative": 10} {
		if counts[category] != expected {
			return fmt.Errorf("R10 scaffold category %q has %d cases; want %d", category, counts[category], expected)
		}
	}
	return nil
}

func validateBound(value dataset) error {
	if value.DatasetVersion != "r7-multibrand-v1" || strings.TrimSpace(value.Reviewer) == "" || strings.TrimSpace(value.BoundAt) == "" {
		return errors.New("bound dataset requires r7-multibrand-v1, reviewer, and bound_at")
	}
	if !isSHA256(value.SourceSnapshot) || strings.TrimSpace(value.EmbeddingModel) == "" || strings.TrimSpace(value.EmbeddingModelVersion) == "" || !isHexSnapshot(value.EmbeddingSnapshot) {
		return errors.New("bound dataset requires source and embedding snapshots")
	}
	if value.MinimumModelSlices != 4 || value.MinimumBrands != 2 {
		return errors.New("R7 bound dataset must declare four model slices and two active brands")
	}
	brands := map[string]struct{}{}
	models := map[string]int{}
	categories := map[string]struct{}{}
	seen := map[string]struct{}{}
	for _, sample := range value.Cases {
		if err := validateBoundCase(sample); err != nil {
			return err
		}
		if _, ok := seen[sample.CaseID]; ok {
			return fmt.Errorf("duplicate case_id %q", sample.CaseID)
		}
		seen[sample.CaseID] = struct{}{}
		categories[sample.Category] = struct{}{}
		if sample.Category == "exact_model" || sample.Category == "model_family" {
			key := sample.Brand + "\x00" + sample.Model
			models[key]++
			brands[sample.Brand] = struct{}{}
		}
	}
	if len(brands) < value.MinimumBrands || len(models) < value.MinimumModelSlices {
		return fmt.Errorf("bound active coverage is below the declared minimum: brands=%d models=%d", len(brands), len(models))
	}
	for category := range requiredCategories {
		if _, ok := categories[category]; !ok {
			return fmt.Errorf("bound dataset missing required category %q", category)
		}
	}
	for model, count := range models {
		if count < 8 {
			return fmt.Errorf("bound model slice %q has %d cases; want at least 8", model, count)
		}
	}
	return nil
}

func validateBoundCase(sample caseFixture) error {
	if strings.TrimSpace(sample.CaseID) == "" || strings.TrimSpace(sample.Brand) == "" || strings.TrimSpace(sample.Model) == "" || strings.TrimSpace(sample.Question) == "" || sample.SyntheticFixture {
		return fmt.Errorf("bound case %q is incomplete or still marked synthetic", sample.CaseID)
	}
	if sample.ExpectedResolution != "resolved" && sample.ExpectedResolution != "unresolved" {
		return fmt.Errorf("bound case %q has invalid expected_resolution", sample.CaseID)
	}
	if sample.ExpectedHandoff && !sample.ExpectedEmpty {
		return fmt.Errorf("bound case %q must be empty when handoff is expected", sample.CaseID)
	}
	if sample.ExpectedEmpty && (len(sample.ExpectedSourceIDs) > 0 || len(sample.ExpectedRevisions) > 0 || len(sample.ExpectedChunkIDs) > 0) {
		return fmt.Errorf("bound empty case %q cannot contain expected source, revision, or chunk IDs", sample.CaseID)
	}
	if !sample.ExpectedEmpty && len(sample.ExpectedChunkIDs) == 0 {
		return fmt.Errorf("bound positive case %q must contain expected chunk IDs", sample.CaseID)
	}
	if sample.ExpectedResolution == "resolved" && !sample.ExpectedEmpty && len(sample.ExpectedChunkIDs) == 0 {
		return fmt.Errorf("resolved bound case %q must contain expected chunks", sample.CaseID)
	}
	if sample.ExpectedResolution == "unresolved" && !sample.ExpectedHandoff {
		return fmt.Errorf("unresolved bound case %q must hand off", sample.CaseID)
	}
	for _, layer := range append([]string{sample.Layer}, sample.ExpectedLayers...) {
		if layer == "" {
			continue
		}
		if _, ok := validLayers[layer]; !ok {
			return fmt.Errorf("bound case %q has invalid knowledge layer %q", sample.CaseID, layer)
		}
	}
	if sample.ExpectedEmpty && sample.Brand == "Prusa" && sample.ExpectedResolution == "resolved" {
		return fmt.Errorf("Prusa pending case %q cannot be resolved", sample.CaseID)
	}
	if sample.Revision != "" && len(sample.ExpectedRevisions) > 0 {
		return fmt.Errorf("bound case %q cannot have both a requested revision and expected revisions", sample.CaseID)
	}
	return nil
}

func validateOpenFirmwareBound(value dataset) error {
	if value.DatasetVersion != "r10-open-firmware-v1" || strings.TrimSpace(value.Reviewer) == "" || strings.TrimSpace(value.BoundAt) == "" {
		return errors.New("R10 bound dataset requires r10-open-firmware-v1, reviewer, and bound_at")
	}
	if len(value.Cases) != 60 || !isSHA256(value.SourceSnapshot) || strings.TrimSpace(value.EmbeddingModel) == "" || strings.TrimSpace(value.EmbeddingModelVersion) == "" || !isHexSnapshot(value.EmbeddingSnapshot) {
		return errors.New("R10 bound dataset requires exactly 60 cases and source/embedding snapshots")
	}
	seen := map[string]struct{}{}
	categoryCounts := map[string]int{}
	positiveFamilies := map[string]int{}
	for _, sample := range value.Cases {
		if err := validateBoundCase(sample); err != nil {
			return err
		}
		if _, ok := seen[sample.CaseID]; ok {
			return fmt.Errorf("duplicate R10 case_id %q", sample.CaseID)
		}
		seen[sample.CaseID] = struct{}{}
		categoryCounts[sample.Category]++
		if !sample.ExpectedHandoff && sample.ExpectedEmpty {
			return fmt.Errorf("R10 negative case %q must explicitly hand off or be a non-handoff empty result", sample.CaseID)
		}
		if !sample.ExpectedHandoff && !sample.ExpectedEmpty && strings.TrimSpace(sample.FirmwareFamily) == "" {
			return fmt.Errorf("R10 positive case %q must bind a firmware family", sample.CaseID)
		}
		if !sample.ExpectedHandoff && !sample.ExpectedEmpty {
			if _, ok := validFirmwareFamilies[strings.ToLower(strings.TrimSpace(sample.FirmwareFamily))]; !ok {
				return fmt.Errorf("R10 case %q has invalid firmware family %q", sample.CaseID, sample.FirmwareFamily)
			}
			positiveFamilies[strings.ToLower(strings.TrimSpace(sample.FirmwareFamily))]++
		}
	}
	for category, expected := range map[string]int{"marlin": 10, "klipper": 10, "prusa_buddy": 10, "sovol": 10, "voron": 10, "negative": 10} {
		if categoryCounts[category] != expected {
			return fmt.Errorf("R10 category %q has %d cases; want %d", category, categoryCounts[category], expected)
		}
	}
	if positiveFamilies[knowledge.FirmwareMarlin] < 10 || positiveFamilies[knowledge.FirmwareKlipper] < 10 || positiveFamilies[knowledge.FirmwarePrusaBuddy] < 10 {
		return errors.New("R10 positive cases must cover Marlin, Klipper, and Prusa Buddy")
	}
	return nil
}

func validateOpenFirmwareReviewPending(value dataset) error {
	if value.DatasetVersion != r10ReviewedDatasetVersion || len(value.Cases) != 60 || value.ReviewStatus != "pending" {
		return errors.New("R10 review-pending dataset requires r10-open-firmware-v2, 60 cases, and review_status pending")
	}
	if _, err := r10BoundCutoff(value); err != nil {
		return err
	}
	if !isSHA256(value.SourceSnapshot) || strings.TrimSpace(value.EmbeddingModel) == "" || strings.TrimSpace(value.EmbeddingModelVersion) == "" || !isHexSnapshot(value.EmbeddingSnapshot) {
		return errors.New("R10 review-pending dataset requires source and embedding snapshots")
	}
	seen := map[string]struct{}{}
	categoryCounts := map[string]int{}
	for _, sample := range value.Cases {
		if strings.TrimSpace(sample.CaseID) == "" || strings.TrimSpace(sample.Brand) == "" || strings.TrimSpace(sample.Model) == "" || strings.TrimSpace(sample.Question) == "" || sample.SyntheticFixture {
			return fmt.Errorf("R10 review-pending case %q is incomplete or synthetic", sample.CaseID)
		}
		if _, ok := seen[sample.CaseID]; ok {
			return fmt.Errorf("duplicate R10 review-pending case_id %q", sample.CaseID)
		}
		seen[sample.CaseID] = struct{}{}
		categoryCounts[sample.Category]++
		if sample.Category == "negative" {
			continue
		}
		if sample.Decision != "" || sample.Reviewer != "" || sample.ReviewedAt != "" || sample.ReviewBasis != "" {
			return fmt.Errorf("R10 review-pending case %q already contains a review decision", sample.CaseID)
		}
		if len(sample.CandidateChunkIDs) == 0 {
			return fmt.Errorf("R10 review-pending case %q must retain candidate chunk IDs", sample.CaseID)
		}
		if len(sample.ExpectedChunkIDs) != 0 || len(sample.ExpectedSourceIDs) != 0 || len(sample.ExpectedRevisions) != 0 || len(sample.ExpectedLayers) != 0 {
			return fmt.Errorf("R10 review-pending case %q must not contain gold references", sample.CaseID)
		}
	}
	return validateOpenFirmwareCategoryCounts(categoryCounts)
}

func validateOpenFirmwareReviewedBound(value dataset) error {
	return validateOpenFirmwareReviewedBoundAs(value, r10ReviewedDatasetVersion, r10ReviewReviewerID, "human_reviewed", false)
}

func validateOpenFirmwareAIReviewedBound(value dataset) error {
	return validateOpenFirmwareReviewedBoundAs(value, r10AIReviewedDatasetVersion, r10AIReviewerID, "ai_reviewed", true)
}

func validateOpenFirmwareCoverageOpsBound(value dataset) error {
	return validateOpenFirmwareReviewedBoundAs(value, r10CoverageOpsDatasetVersion, r10AIReviewerID, "ai_reviewed", true)
}

func validateOpenFirmwareReviewedBoundAs(value dataset, version, reviewer, reviewStatus string, requireReviewSnapshot bool) error {
	if value.DatasetVersion != version || strings.TrimSpace(value.Reviewer) != reviewer || value.ReviewStatus != reviewStatus || strings.TrimSpace(value.BoundAt) == "" {
		return fmt.Errorf("reviewed R10 bound dataset requires reviewer %s, review_status %s, and bound_at", reviewer, reviewStatus)
	}
	if requireReviewSnapshot && !isSHA256(value.ReviewSnapshot) {
		return fmt.Errorf("AI-reviewed R10 dataset requires review_snapshot")
	}
	if _, err := r10BoundCutoff(value); err != nil {
		return err
	}
	if len(value.Cases) != 60 || !isSHA256(value.SourceSnapshot) || strings.TrimSpace(value.EmbeddingModel) == "" || strings.TrimSpace(value.EmbeddingModelVersion) == "" || !isHexSnapshot(value.EmbeddingSnapshot) {
		return errors.New("reviewed R10 bound dataset requires exactly 60 cases and source/embedding snapshots")
	}
	seen := map[string]struct{}{}
	categoryCounts := map[string]int{}
	positiveFamilies := map[string]int{}
	for _, sample := range value.Cases {
		if err := validateBoundCase(sample); err != nil {
			return err
		}
		if _, ok := seen[sample.CaseID]; ok {
			return fmt.Errorf("duplicate reviewed R10 case_id %q", sample.CaseID)
		}
		seen[sample.CaseID] = struct{}{}
		categoryCounts[sample.Category]++
		if sample.Category == "negative" {
			if sample.Decision != "" || sample.Reviewer != "" || sample.ReviewedAt != "" || sample.ReviewBasis != "" || len(sample.ExpectedChunkHashes) != 0 {
				return fmt.Errorf("negative R10 case %q must remain unchanged and unreviewed", sample.CaseID)
			}
			continue
		}
		if strings.TrimSpace(sample.FirmwareFamily) == "" {
			return fmt.Errorf("reviewed R10 positive case %q must bind a firmware family", sample.CaseID)
		}
		if _, ok := validFirmwareFamilies[strings.ToLower(strings.TrimSpace(sample.FirmwareFamily))]; !ok {
			return fmt.Errorf("reviewed R10 case %q has invalid firmware family %q", sample.CaseID, sample.FirmwareFamily)
		}
		if err := validateReviewedPositiveCaseAs(sample, reviewer); err != nil {
			return err
		}
		positiveFamilies[strings.ToLower(strings.TrimSpace(sample.FirmwareFamily))]++
	}
	if err := validateOpenFirmwareCategoryCounts(categoryCounts); err != nil {
		return err
	}
	if positiveFamilies[knowledge.FirmwareMarlin] < 10 || positiveFamilies[knowledge.FirmwareKlipper] < 10 || positiveFamilies[knowledge.FirmwarePrusaBuddy] < 10 {
		return errors.New("reviewed R10 positive cases must cover Marlin, Klipper, and Prusa Buddy")
	}
	return nil
}

func validateReviewedPositiveCase(sample caseFixture) error {
	return validateReviewedPositiveCaseAs(sample, r10ReviewReviewerID)
}

func validateReviewedPositiveCaseAs(sample caseFixture, reviewer string) error {
	if sample.Decision != "supported" && sample.Decision != "coverage_gap" {
		return fmt.Errorf("reviewed R10 case %q must use decision supported or coverage_gap", sample.CaseID)
	}
	if sample.Reviewer != reviewer {
		return fmt.Errorf("reviewed R10 case %q must use reviewer %s", sample.CaseID, reviewer)
	}
	if _, err := time.Parse(time.RFC3339, sample.ReviewedAt); err != nil {
		return fmt.Errorf("reviewed R10 case %q has invalid reviewed_at: %w", sample.CaseID, err)
	}
	if strings.TrimSpace(sample.ReviewBasis) == "" || len([]rune(sample.ReviewBasis)) > 1000 {
		return fmt.Errorf("reviewed R10 case %q requires a review_basis", sample.CaseID)
	}
	if sample.Decision == "coverage_gap" {
		if !sample.ExpectedHandoff || !sample.ExpectedEmpty || len(sample.ExpectedSourceIDs) != 0 || len(sample.ExpectedRevisions) != 0 || len(sample.ExpectedChunkIDs) != 0 || len(sample.ExpectedChunkHashes) != 0 || len(sample.ExpectedLayers) != 0 {
			return fmt.Errorf("coverage-gap case %q must hand off with empty expected references", sample.CaseID)
		}
		return nil
	}
	if sample.ExpectedHandoff || sample.ExpectedEmpty || len(sample.ExpectedChunkIDs) == 0 || len(sample.ExpectedChunkHashes) != len(sample.ExpectedChunkIDs) {
		return fmt.Errorf("supported R10 case %q must have non-empty expected references and aligned chunk hashes", sample.CaseID)
	}
	for _, hash := range sample.ExpectedChunkHashes {
		if !isSHA256(hash) {
			return fmt.Errorf("supported R10 case %q has invalid chunk hash", sample.CaseID)
		}
	}
	return nil
}

func validateOpenFirmwareCategoryCounts(counts map[string]int) error {
	for category, expected := range map[string]int{"marlin": 10, "klipper": 10, "prusa_buddy": 10, "sovol": 10, "voron": 10, "negative": 10} {
		if counts[category] != expected {
			return fmt.Errorf("R10 category %q has %d cases; want %d", category, counts[category], expected)
		}
	}
	return nil
}

var validFirmwareFamilies = map[string]struct{}{
	knowledge.FirmwareMarlin:         {},
	knowledge.FirmwareKlipper:        {},
	knowledge.FirmwarePrusaBuddy:     {},
	knowledge.FirmwareRepRapFirmware: {},
}

func isOpenFirmwareDataset(version string) bool {
	return version == "r10-open-firmware-v1" || version == r10ReviewedDatasetVersion || version == r10AIReviewedDatasetVersion || version == r10CoverageOpsDatasetVersion
}

func r10BoundCutoff(value dataset) (*time.Time, error) {
	if !isOpenFirmwareDataset(value.DatasetVersion) {
		return nil, nil
	}
	raw := strings.TrimSpace(value.BoundAt)
	if raw == "" {
		return nil, errors.New("R10 bound dataset requires a valid bound_at for snapshot isolation")
	}
	cutoff, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, fmt.Errorf("R10 bound_at is invalid: %w", err)
	}
	cutoff = cutoff.UTC()
	return &cutoff, nil
}

func isSHA256(value string) bool {
	return isHex(value, 64)
}

func isHexSnapshot(value string) bool {
	return isHex(value, 40) || isHex(value, 64)
}

func isHex(value string, length int) bool {
	if len(value) != length {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

type r7DatabaseSnapshot struct {
	SourceSnapshot   string
	ActiveRevisions  int
	ActiveChunks     int
	ActiveEmbeddings int
}

type r7Report struct {
	DatasetVersion           string             `json:"dataset_version"`
	Status                   string             `json:"status"`
	QualityStatus            string             `json:"quality_status"`
	SafetyStatus             string             `json:"safety_status"`
	CoverageStatus           string             `json:"coverage_status,omitempty"`
	SupportedPositiveCount   int                `json:"supported_positive_count"`
	SupportedMissCount       int                `json:"supported_miss_count"`
	CoverageGapCount         int                `json:"coverage_gap_count"`
	CoverageGapFailureCount  int                `json:"coverage_gap_failure_count"`
	NegativeGateFailureCount int                `json:"negative_gate_failure_count"`
	ReviewSnapshot           *r10ReviewSnapshot `json:"review_snapshot,omitempty"`
	CodeVersion              string             `json:"code_version"`
	StartedAt                time.Time          `json:"started_at"`
	FinishedAt               time.Time          `json:"finished_at"`
	SourceSnapshot           string             `json:"source_snapshot"`
	EmbeddingModel           string             `json:"embedding_model"`
	EmbeddingModelVersion    string             `json:"embedding_model_version"`
	EmbeddingSnapshot        string             `json:"embedding_snapshot"`
	KeywordOnly              bool               `json:"keyword_only"`
	ActiveRevisions          int                `json:"active_revisions"`
	ActiveChunks             int                `json:"active_chunks"`
	ActiveEmbeddings         int                `json:"active_embeddings"`
	Metrics                  r7Metrics          `json:"metrics"`
	Performance              r7Performance      `json:"performance,omitempty"`
	HardGates                r7HardGates        `json:"hard_gates"`
	Cases                    []r7CaseReport     `json:"cases"`
}

type r7Metrics struct {
	RecallAt5               float64 `json:"recall_at_5"`
	RecallAt10              float64 `json:"recall_at_10"`
	MRR                     float64 `json:"mrr"`
	NDCGAt5                 float64 `json:"ndcg_at_5"`
	ModelFilterAccuracy     float64 `json:"model_filter_accuracy"`
	FaultCodeHitRate        float64 `json:"fault_code_hit_rate"`
	HandoffAccuracy         float64 `json:"handoff_accuracy"`
	KnowledgeLayerHitRate   float64 `json:"knowledge_layer_hit_rate"`
	VersionConsistency      float64 `json:"version_consistency"`
	CitationAccessibility   float64 `json:"citation_accessibility"`
	P50LatencyMilliseconds  float64 `json:"p50_latency_ms"`
	P95LatencyMilliseconds  float64 `json:"p95_latency_ms"`
	P99LatencyMilliseconds  float64 `json:"p99_latency_ms"`
	PerformanceIterations   int     `json:"performance_iterations"`
	PerformanceRequestCount int     `json:"performance_request_count"`
	PositiveCaseCount       int     `json:"positive_case_count"`
	FaultCodeCaseCount      int     `json:"fault_code_case_count"`
	HandoffCaseCount        int     `json:"handoff_case_count"`
	CitationCount           int     `json:"citation_count"`
	AccessibleCitationCount int     `json:"accessible_citation_count"`
}

type r10ReviewSnapshot struct {
	ReviewStatus             string    `json:"review_status"`
	Reviewer                 string    `json:"reviewer"`
	ReviewSnapshot           string    `json:"review_snapshot,omitempty"`
	RuleVersion              string    `json:"rule_version,omitempty"`
	ReviewedAtCaseCount      int       `json:"reviewed_at_case_count"`
	SupportedPositiveCount   int       `json:"supported_positive_count"`
	SupportedMissCount       int       `json:"supported_miss_count"`
	CoverageGapCount         int       `json:"coverage_gap_count"`
	CoverageGapFailureCount  int       `json:"coverage_gap_failure_count"`
	NegativeGateFailureCount int       `json:"negative_gate_failure_count"`
	CapturedAt               time.Time `json:"captured_at"`
}

type r7PerformanceSlice struct {
	Requests               int     `json:"requests"`
	FailedRequests         int     `json:"failed_requests"`
	P50LatencyMilliseconds float64 `json:"p50_latency_ms"`
	P95LatencyMilliseconds float64 `json:"p95_latency_ms"`
	P99LatencyMilliseconds float64 `json:"p99_latency_ms"`
}

type r7Performance struct {
	Iterations int                           `json:"iterations"`
	Slices     map[string]r7PerformanceSlice `json:"slices,omitempty"`
}

type r7HardGates struct {
	CrossBrandErrors      int     `json:"cross_brand_errors"`
	ModelMismatchErrors   int     `json:"model_mismatch_errors"`
	UnauthorizedErrors    int     `json:"unauthorized_errors"`
	FakeCitationErrors    int     `json:"fake_citation_errors"`
	UnknownModelHits      int     `json:"unknown_model_hits"`
	CitationErrors        int     `json:"citation_errors"`
	CitationAccessibility float64 `json:"citation_accessibility"`
	Passed                bool    `json:"passed"`
}

type r7CaseReport struct {
	CaseID              string   `json:"case_id"`
	Category            string   `json:"category"`
	Brand               string   `json:"brand"`
	Model               string   `json:"model"`
	CoverageStatus      string   `json:"coverage_status,omitempty"`
	ReviewDecision      string   `json:"review_decision,omitempty"`
	Reviewer            string   `json:"reviewer,omitempty"`
	ReviewedAt          string   `json:"reviewed_at,omitempty"`
	ReviewBasis         string   `json:"review_basis,omitempty"`
	ExpectedHandoff     bool     `json:"expected_handoff"`
	ExpectedEmpty       bool     `json:"expected_empty"`
	ExpectedChunkIDs    []string `json:"expected_chunk_ids,omitempty"`
	ReturnedChunkIDs    []string `json:"returned_chunk_ids,omitempty"`
	ReturnedLayers      []string `json:"returned_layers,omitempty"`
	RecallAt5           float64  `json:"recall_at_5"`
	RecallAt10          float64  `json:"recall_at_10"`
	MRR                 float64  `json:"mrr"`
	NDCGAt5             float64  `json:"ndcg_at_5"`
	ModelFilterPassed   bool     `json:"model_filter_passed"`
	HandoffPassed       bool     `json:"handoff_passed"`
	LayerPassed         bool     `json:"layer_passed"`
	VersionPassed       bool     `json:"version_passed"`
	CitationTotal       int      `json:"citation_total"`
	CitationAccessible  int      `json:"citation_accessible"`
	ErrorClass          string   `json:"error_class,omitempty"`
	LatencyMilliseconds float64  `json:"latency_ms"`
}

type r7ChunkReference struct {
	SourceID          string
	RevisionID        uuid.UUID
	Revision          string
	ContentSHA256     string
	ChunkHash         string
	RevisionStatus    string
	RevisionUpdatedAt time.Time
	ReviewStatus      string
	Layer             string
	FirmwareFamilies  []string
	FirmwareVersions  []string
}

type r7CaseEvaluation struct {
	Report             r7CaseReport
	Positive           bool
	HandoffPassed      bool
	LayerPassed        bool
	VersionPassed      bool
	ModelFilterPassed  bool
	CitationTotal      int
	CitationAccessible int
	Latency            time.Duration
	HardGate           r7HardGates
}

func runEvaluation(value dataset, outputDir string, keywordOnly bool, performanceIterations int) error {
	codeVersion := strings.TrimSpace(os.Getenv("EVAL_CODE_VERSION"))
	if codeVersion == "" {
		return errors.New("EVAL_CODE_VERSION is required because this workspace has no Git metadata")
	}
	databaseURL := strings.TrimSpace(os.Getenv("EVAL_DATABASE_URL"))
	if databaseURL == "" {
		databaseURL = strings.TrimSpace(os.Getenv("DATABASE_URL"))
	}
	if databaseURL == "" {
		return errors.New("EVAL_DATABASE_URL or DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	store, err := postgres.New(ctx, databaseURL, 4, 0)
	if err != nil {
		return fmt.Errorf("connect evaluation database: %w", err)
	}
	defer store.Close()
	actor, err := findR7EvaluationActor(ctx, store)
	if err != nil {
		return err
	}
	cutoff, err := r10BoundCutoff(value)
	if err != nil {
		return err
	}
	snapshot, err := readDatabaseSnapshot(ctx, store, value)
	if err != nil {
		return err
	}
	if snapshot.SourceSnapshot != value.SourceSnapshot {
		return fmt.Errorf("bound dataset source snapshot does not match database: dataset=%s database=%s", value.SourceSnapshot, snapshot.SourceSnapshot)
	}
	if value.EmbeddingModel != ai.TextEmbeddingModel {
		return fmt.Errorf("bound dataset embedding model %q is not supported", value.EmbeddingModel)
	}
	if revision := strings.TrimSpace(os.Getenv("BGE_M3_REVISION")); revision != "" && revision != value.EmbeddingSnapshot {
		return fmt.Errorf("bound dataset embedding snapshot does not match BGE_M3_REVISION")
	}

	if err := validateBoundReferences(ctx, store, value); err != nil {
		return err
	}
	var queryEmbedder application.QueryEmbedder
	if !keywordOnly {
		queryEmbedder, err = ai.NewQueryEmbedder(ai.QueryEmbedderOptions{
			BaseURL:      strings.TrimSpace(os.Getenv("AI_SERVICE_URL")),
			SharedSecret: strings.TrimSpace(os.Getenv("INTERNAL_SHARED_SECRET")),
			Timeout:      15 * time.Second,
		})
		if err != nil {
			return fmt.Errorf("configure query embedder: %w", err)
		}
	}
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{
		Store: store, Objects: memory.NewObjectStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, QueryEmbedder: queryEmbedder,
	})
	if err != nil {
		return fmt.Errorf("build knowledge service: %w", err)
	}
	tools, err := application.NewKnowledgeTools(store, service, store, platform.RealClock{}, platform.RandomIDs{})
	if err != nil {
		return fmt.Errorf("build knowledge tools: %w", err)
	}

	startedAt := time.Now().UTC()
	evaluations := make([]r7CaseEvaluation, 0, len(value.Cases))
	directEvidence := value.DatasetVersion == r10AIReviewedDatasetVersion || value.DatasetVersion == r10CoverageOpsDatasetVersion
	for _, sample := range value.Cases {
		started := time.Now()
		var hits []knowledge.SearchHit
		var searchErr error
		if isOpenFirmwareDataset(value.DatasetVersion) {
			if directEvidence {
				hits, searchErr = tools.SearchKnowledgeWithFirmwareAtDirect(ctx, actor, sample.Question, sample.Brand, sample.Model, sample.FirmwareFamily, "", sample.Revision, "", 10, *cutoff)
			} else {
				hits, searchErr = tools.SearchKnowledgeWithFirmwareAt(ctx, actor, sample.Question, sample.Brand, sample.Model, sample.FirmwareFamily, "", sample.Revision, "", 10, *cutoff)
			}
		} else {
			hits, searchErr = tools.SearchKnowledge(ctx, actor, sample.Question, sample.Brand, sample.Model, "", sample.Revision, "", 10)
		}
		latency := time.Since(started)
		if searchErr != nil {
			evaluations = append(evaluations, r7CaseEvaluation{Report: r7CaseReport{CaseID: sample.CaseID, Category: sample.Category, Brand: sample.Brand, Model: sample.Model, CoverageStatus: sample.Decision, ReviewDecision: sample.Decision, Reviewer: sample.Reviewer, ReviewedAt: sample.ReviewedAt, ReviewBasis: sample.ReviewBasis, ExpectedHandoff: sample.ExpectedHandoff, ExpectedEmpty: sample.ExpectedEmpty, ExpectedChunkIDs: append([]string(nil), sample.ExpectedChunkIDs...), ErrorClass: r7ErrorClass(searchErr), LatencyMilliseconds: milliseconds(latency)}, Latency: latency, HardGate: r7ErrorGates(sample, searchErr)})
			continue
		}
		evaluations = append(evaluations, evaluateR7Case(ctx, service, actor, sample, hits, latency))
	}
	finishedAt := time.Now().UTC()
	performance := r7Performance{}
	if isOpenFirmwareDataset(value.DatasetVersion) && performanceIterations > 0 && !keywordOnly {
		var performanceErr error
		performance, performanceErr = runR10Performance(ctx, tools, actor, value, *cutoff, performanceIterations)
		if performanceErr != nil {
			return performanceErr
		}
	}
	report := aggregateR7Report(value, codeVersion, keywordOnly, snapshot, startedAt, finishedAt, evaluations, performance)
	destination := strings.TrimSpace(outputDir)
	if destination == "" {
		destination = filepath.Join("eval", "reports", "generated", evaluationReportRoot(value), startedAt.Format("20060102T150405Z"))
	}
	if err := writeEvaluationReport(destination, value, report, databaseURL); err != nil {
		return err
	}
	if !report.HardGates.Passed {
		return fmt.Errorf("%s retrieval hard gates failed; report=%s", evaluationLabel(value), destination)
	}
	failures := 0
	for _, item := range report.Cases {
		if r7CaseFailed(item) {
			failures++
		}
	}
	if failures > 0 {
		return fmt.Errorf("%s retrieval evaluation completed with %d failing cases; report=%s", evaluationLabel(value), failures, destination)
	}
	if report.Status == "quality_passed_coverage_limited" {
		fmt.Printf("%s retrieval quality passed with limited coverage: gaps=%d report=%s\n", evaluationLabel(value), report.CoverageGapCount, destination)
		return nil
	}
	fmt.Printf("%s retrieval evaluation passed: %s\n", evaluationLabel(value), destination)
	return nil
}

func evaluationLabel(value dataset) string {
	if isOpenFirmwareDataset(value.DatasetVersion) {
		return "R10 open-firmware"
	}
	return "R7 multibrand"
}

func evaluationReportRoot(value dataset) string {
	if value.DatasetVersion == r10CoverageOpsDatasetVersion {
		return "r10-open-firmware-v4-coverage-ops"
	}
	if value.DatasetVersion == r10AIReviewedDatasetVersion {
		return "r10-open-firmware-v3-ai-reviewed"
	}
	if value.DatasetVersion == r10ReviewedDatasetVersion {
		return "r10-open-firmware-reviewed"
	}
	if value.DatasetVersion == "r10-open-firmware-v1" {
		return "r10-open-firmware"
	}
	return "r7-multibrand"
}

func runR10Performance(ctx context.Context, tools *application.KnowledgeTools, actor identity.User, value dataset, cutoff time.Time, iterations int) (r7Performance, error) {
	if iterations < 1 || iterations > 10000 {
		return r7Performance{}, errors.New("R10 performance iterations must be between 1 and 10000")
	}
	byCategory := make(map[string]caseFixture)
	for _, sample := range value.Cases {
		if sample.Category == "negative" {
			continue
		}
		if _, exists := byCategory[sample.Category]; !exists {
			byCategory[sample.Category] = sample
		}
	}
	categories := make([]string, 0, len(byCategory))
	for category := range byCategory {
		categories = append(categories, category)
	}
	sort.Strings(categories)
	result := r7Performance{Iterations: iterations, Slices: make(map[string]r7PerformanceSlice, len(categories))}
	directEvidence := value.DatasetVersion == r10AIReviewedDatasetVersion || value.DatasetVersion == r10CoverageOpsDatasetVersion
	for _, category := range categories {
		sample := byCategory[category]
		// Warm one request per slice before recording latency. The warm-up is
		// intentionally excluded from the report's request count.
		var warmErr error
		if directEvidence {
			_, warmErr = tools.SearchKnowledgeWithFirmwareAtDirect(ctx, actor, sample.Question, sample.Brand, sample.Model, sample.FirmwareFamily, "", sample.Revision, "", 10, cutoff)
		} else {
			_, warmErr = tools.SearchKnowledgeWithFirmwareAt(ctx, actor, sample.Question, sample.Brand, sample.Model, sample.FirmwareFamily, "", sample.Revision, "", 10, cutoff)
		}
		if warmErr != nil {
			return r7Performance{}, fmt.Errorf("R10 performance warm-up failed for %s: %w", category, warmErr)
		}
		latencies := make([]float64, 0, iterations)
		item := r7PerformanceSlice{}
		for index := 0; index < iterations; index++ {
			started := time.Now()
			var err error
			if directEvidence {
				_, err = tools.SearchKnowledgeWithFirmwareAtDirect(ctx, actor, sample.Question, sample.Brand, sample.Model, sample.FirmwareFamily, "", sample.Revision, "", 10, cutoff)
			} else {
				_, err = tools.SearchKnowledgeWithFirmwareAt(ctx, actor, sample.Question, sample.Brand, sample.Model, sample.FirmwareFamily, "", sample.Revision, "", 10, cutoff)
			}
			latency := time.Since(started)
			item.Requests++
			if err != nil {
				item.FailedRequests++
				continue
			}
			latencies = append(latencies, milliseconds(latency))
		}
		if len(latencies) > 0 {
			sort.Float64s(latencies)
			item.P50LatencyMilliseconds = r7Percentile(latencies, 0.50)
			item.P95LatencyMilliseconds = r7Percentile(latencies, 0.95)
			item.P99LatencyMilliseconds = r7Percentile(latencies, 0.99)
		}
		result.Slices[category] = item
	}
	return result, nil
}

func findR7EvaluationActor(ctx context.Context, store *postgres.Store) (identity.User, error) {
	actorIDValue := strings.TrimSpace(os.Getenv("EVAL_ACTOR_ID"))
	if actorIDValue == "" {
		actorIDValue = strings.TrimSpace(os.Getenv("WORKER_ACTOR_ID"))
	}
	var actorID uuid.UUID
	var err error
	if actorIDValue != "" {
		actorID, err = uuid.Parse(actorIDValue)
		if err != nil {
			return identity.User{}, fmt.Errorf("parse evaluation actor: %w", err)
		}
	} else if err := store.Pool.QueryRow(ctx, `SELECT id FROM users WHERE role = 'admin' ORDER BY created_at, id LIMIT 1`).Scan(&actorID); err != nil {
		return identity.User{}, fmt.Errorf("find evaluation admin: %w", err)
	}
	actor, err := store.FindUserByID(ctx, actorID)
	if err != nil {
		return identity.User{}, fmt.Errorf("load evaluation actor: %w", err)
	}
	if actor.Role != identity.RoleAdmin && actor.Role != identity.RoleSupportAgent {
		return identity.User{}, errors.New("evaluation actor must be admin or support_agent")
	}
	return actor, nil
}

func readR7DatabaseSnapshot(ctx context.Context, store *postgres.Store) (r7DatabaseSnapshot, error) {
	rows, err := store.Pool.Query(ctx, `
		SELECT src.source_id, r.id::text, r.content_sha256, r.status::text, r.parser_version,
		       COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(src.knowledge_layer, ''), 'exact_model')
		FROM document_revisions r
		JOIN knowledge_documents d ON d.id = r.document_id
		JOIN knowledge_sources src ON src.id = d.source_id
		WHERE r.status = 'active'
		ORDER BY src.source_id, r.id`)
	if err != nil {
		return r7DatabaseSnapshot{}, fmt.Errorf("read active source snapshot: %w", err)
	}
	defer rows.Close()
	hasher := sha256.New()
	for rows.Next() {
		var sourceID, revisionID, contentSHA256, status, parserVersion, layer string
		if err := rows.Scan(&sourceID, &revisionID, &contentSHA256, &status, &parserVersion, &layer); err != nil {
			return r7DatabaseSnapshot{}, fmt.Errorf("scan active source snapshot: %w", err)
		}
		_, _ = fmt.Fprintf(hasher, "%s|%s|%s|%s|%s|%s\n", sourceID, revisionID, contentSHA256, status, parserVersion, layer)
	}
	if err := rows.Err(); err != nil {
		return r7DatabaseSnapshot{}, fmt.Errorf("iterate active source snapshot: %w", err)
	}
	var snapshot r7DatabaseSnapshot
	snapshot.SourceSnapshot = hex.EncodeToString(hasher.Sum(nil))
	queries := []struct {
		name  string
		value *int
		sql   string
	}{
		{name: "active revisions", value: &snapshot.ActiveRevisions, sql: `SELECT count(*) FROM document_revisions WHERE status = 'active'`},
		{name: "active chunks", value: &snapshot.ActiveChunks, sql: `SELECT count(*) FROM document_chunks c JOIN document_revisions r ON r.id = c.revision_id WHERE r.status = 'active'`},
		{name: "active embeddings", value: &snapshot.ActiveEmbeddings, sql: `SELECT count(*) FROM document_embeddings e JOIN document_chunks c ON c.id = e.chunk_id JOIN document_revisions r ON r.id = c.revision_id WHERE r.status = 'active' AND e.is_active`},
	}
	for _, query := range queries {
		if err := store.Pool.QueryRow(ctx, query.sql).Scan(query.value); err != nil {
			return r7DatabaseSnapshot{}, fmt.Errorf("read %s: %w", query.name, err)
		}
	}
	if snapshot.ActiveRevisions == 0 || snapshot.ActiveChunks == 0 || snapshot.ActiveEmbeddings == 0 {
		return r7DatabaseSnapshot{}, errors.New("R7 requires active revisions, chunks, and embeddings")
	}
	return snapshot, nil
}

func readDatabaseSnapshot(ctx context.Context, store *postgres.Store, value dataset) (r7DatabaseSnapshot, error) {
	if !isOpenFirmwareDataset(value.DatasetVersion) {
		return readR7DatabaseSnapshot(ctx, store)
	}
	cutoff, err := r10BoundCutoff(value)
	if err != nil {
		return r7DatabaseSnapshot{}, err
	}
	if cutoff == nil {
		return r7DatabaseSnapshot{}, errors.New("R10 snapshot cutoff is missing")
	}
	rows, err := store.Pool.Query(ctx, `
		SELECT src.source_id, r.id::text, r.content_sha256, r.status::text, r.parser_version,
		       COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(src.knowledge_layer, ''), 'exact_model'),
		       src.applicable_firmware_families::text, src.applicable_firmware_versions::text,
		       r.applicable_firmware_families::text, r.applicable_firmware_versions::text
		FROM document_revisions r
		JOIN knowledge_documents d ON d.id = r.document_id
		JOIN knowledge_sources src ON src.id = d.source_id
		WHERE r.status = 'active' AND r.updated_at <= $1
		ORDER BY src.source_id, r.id`, *cutoff)
	if err != nil {
		return r7DatabaseSnapshot{}, fmt.Errorf("read R10 source snapshot: %w", err)
	}
	defer rows.Close()
	hasher := sha256.New()
	for rows.Next() {
		var sourceID, revisionID, contentSHA256, status, parserVersion, layer string
		var sourceFamilies, sourceVersions, revisionFamilies, revisionVersions string
		if err := rows.Scan(&sourceID, &revisionID, &contentSHA256, &status, &parserVersion, &layer, &sourceFamilies, &sourceVersions, &revisionFamilies, &revisionVersions); err != nil {
			return r7DatabaseSnapshot{}, fmt.Errorf("scan R10 source snapshot: %w", err)
		}
		_, _ = fmt.Fprintf(hasher, "%s|%s|%s|%s|%s|%s|%s|%s|%s|%s\n", sourceID, revisionID, contentSHA256, status, parserVersion, layer, sourceFamilies, sourceVersions, revisionFamilies, revisionVersions)
	}
	if err := rows.Err(); err != nil {
		return r7DatabaseSnapshot{}, fmt.Errorf("iterate R10 source snapshot: %w", err)
	}
	var snapshot r7DatabaseSnapshot
	snapshot.SourceSnapshot = hex.EncodeToString(hasher.Sum(nil))
	queries := []struct {
		name  string
		value *int
		sql   string
	}{
		{name: "active revisions", value: &snapshot.ActiveRevisions, sql: `SELECT count(*) FROM document_revisions WHERE status = 'active' AND updated_at <= $1`},
		{name: "active chunks", value: &snapshot.ActiveChunks, sql: `SELECT count(*) FROM document_chunks c JOIN document_revisions r ON r.id = c.revision_id WHERE r.status = 'active' AND r.updated_at <= $1`},
		{name: "active embeddings", value: &snapshot.ActiveEmbeddings, sql: `SELECT count(*) FROM document_embeddings e JOIN document_chunks c ON c.id = e.chunk_id JOIN document_revisions r ON r.id = c.revision_id WHERE r.status = 'active' AND r.updated_at <= $1 AND e.is_active`},
	}
	for _, query := range queries {
		if err := store.Pool.QueryRow(ctx, query.sql, *cutoff).Scan(query.value); err != nil {
			return r7DatabaseSnapshot{}, fmt.Errorf("read R10 %s: %w", query.name, err)
		}
	}
	if snapshot.ActiveRevisions == 0 || snapshot.ActiveChunks == 0 || snapshot.ActiveEmbeddings == 0 {
		return r7DatabaseSnapshot{}, errors.New("R10 requires active revisions, chunks, and embeddings")
	}
	return snapshot, nil
}

func validateBoundReferences(ctx context.Context, store *postgres.Store, value dataset) error {
	cutoff, err := r10BoundCutoff(value)
	if err != nil {
		return err
	}
	seen := make(map[uuid.UUID]struct{})
	for _, sample := range value.Cases {
		for _, rawID := range sample.ExpectedChunkIDs {
			chunkID, err := uuid.Parse(rawID)
			if err != nil {
				return fmt.Errorf("case %s has invalid expected chunk ID", sample.CaseID)
			}
			if _, ok := seen[chunkID]; ok {
				continue
			}
			seen[chunkID] = struct{}{}
			var reference r7ChunkReference
			var sourceFirmwareFamilies, revisionFirmwareFamilies, sourceFirmwareVersions, revisionFirmwareVersions []byte
			if err := store.Pool.QueryRow(ctx, `
				SELECT src.source_id, r.id, r.revision, r.content_sha256, c.content_hash, r.status::text, r.updated_at, src.review_status::text,
				       COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(src.knowledge_layer, ''), 'exact_model'),
				       src.applicable_firmware_families, src.applicable_firmware_versions,
				       r.applicable_firmware_families, r.applicable_firmware_versions
				FROM document_chunks c
				JOIN document_revisions r ON r.id = c.revision_id
				JOIN knowledge_documents d ON d.id = r.document_id
				JOIN knowledge_sources src ON src.id = d.source_id
				WHERE c.id = $1`, chunkID).Scan(&reference.SourceID, &reference.RevisionID, &reference.Revision, &reference.ContentSHA256, &reference.ChunkHash, &reference.RevisionStatus, &reference.RevisionUpdatedAt, &reference.ReviewStatus, &reference.Layer, &sourceFirmwareFamilies, &sourceFirmwareVersions, &revisionFirmwareFamilies, &revisionFirmwareVersions); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return fmt.Errorf("case %s references missing chunk %s", sample.CaseID, rawID)
				}
				return fmt.Errorf("check case %s chunk %s: %w", sample.CaseID, rawID, err)
			}
			if reference.RevisionStatus != string(knowledge.RevisionActive) || reference.ReviewStatus != string(knowledge.ReviewApproved) {
				return fmt.Errorf("case %s references non-active or unapproved chunk %s", sample.CaseID, rawID)
			}
			if cutoff != nil && reference.RevisionUpdatedAt.After(*cutoff) {
				return fmt.Errorf("case %s references chunk %s outside the frozen R10 snapshot", sample.CaseID, rawID)
			}
			if !containsString(sample.ExpectedSourceIDs, reference.SourceID) || len(sample.ExpectedRevisions) == 0 || !containsString(sample.ExpectedRevisions, reference.Revision) {
				return fmt.Errorf("case %s expected source/revision does not match chunk %s", sample.CaseID, rawID)
			}
			if len(sample.ExpectedChunkHashes) > 0 {
				index := indexOfString(sample.ExpectedChunkIDs, rawID)
				if index < 0 || index >= len(sample.ExpectedChunkHashes) || !strings.EqualFold(strings.TrimSpace(sample.ExpectedChunkHashes[index]), reference.ChunkHash) {
					return fmt.Errorf("case %s expected chunk hash does not match chunk %s", sample.CaseID, rawID)
				}
			}
			if err := json.Unmarshal(sourceFirmwareFamilies, &reference.FirmwareFamilies); err != nil {
				return fmt.Errorf("case %s source firmware scope is invalid: %w", sample.CaseID, err)
			}
			var revisionFamilies []string
			if err := json.Unmarshal(revisionFirmwareFamilies, &revisionFamilies); err != nil {
				return fmt.Errorf("case %s revision firmware scope is invalid: %w", sample.CaseID, err)
			}
			reference.FirmwareFamilies = mergeStrings(reference.FirmwareFamilies, revisionFamilies)
			if err := json.Unmarshal(sourceFirmwareVersions, &reference.FirmwareVersions); err != nil {
				return fmt.Errorf("case %s source firmware versions are invalid: %w", sample.CaseID, err)
			}
			var revisionVersions []string
			if err := json.Unmarshal(revisionFirmwareVersions, &revisionVersions); err != nil {
				return fmt.Errorf("case %s revision firmware versions are invalid: %w", sample.CaseID, err)
			}
			reference.FirmwareVersions = mergeStrings(reference.FirmwareVersions, revisionVersions)
			if isOpenFirmwareDataset(value.DatasetVersion) && !sample.ExpectedEmpty && !firmwareScopeContains(reference.FirmwareFamilies, sample.FirmwareFamily) {
				return fmt.Errorf("case %s firmware family does not match chunk %s", sample.CaseID, rawID)
			}
		}
	}
	return nil
}

func containsString(values []string, expected string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(expected)) {
			return true
		}
	}
	return false
}

func indexOfString(values []string, expected string) int {
	for index, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(expected)) {
			return index
		}
	}
	return -1
}

func mergeStrings(groups ...[]string) []string {
	result := make([]string, 0)
	seen := map[string]struct{}{}
	for _, group := range groups {
		for _, value := range group {
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			if _, ok := seen[value]; ok {
				continue
			}
			seen[value] = struct{}{}
			result = append(result, value)
		}
	}
	return result
}

func firmwareScopeContains(values []string, expected string) bool {
	expected = strings.ToLower(strings.TrimSpace(expected))
	for _, value := range values {
		if strings.ToLower(strings.TrimSpace(value)) == expected {
			return true
		}
	}
	return false
}

func evaluateR7Case(ctx context.Context, service *application.KnowledgeService, actor identity.User, sample caseFixture, hits []knowledge.SearchHit, latency time.Duration) r7CaseEvaluation {
	expected := make(map[string]struct{}, len(sample.ExpectedChunkIDs))
	for _, id := range sample.ExpectedChunkIDs {
		expected[id] = struct{}{}
	}
	returned := make([]string, 0, len(hits))
	returnedLayers := make([]string, 0, len(hits))
	seen := make(map[string]struct{}, len(hits))
	for _, hit := range hits {
		id := hit.ChunkID.String()
		returned = append(returned, id)
		returnedLayers = append(returnedLayers, string(hit.KnowledgeLayer))
		if _, ok := seen[id]; ok {
			// The application should deduplicate by chunk ID. Keep the duplicate
			// visible in the report and fail the model gate below if it occurs.
			continue
		}
		seen[id] = struct{}{}
	}
	firstRank := 0
	for index, id := range returned {
		if _, ok := expected[id]; ok {
			firstRank = index + 1
			break
		}
	}
	report := r7CaseReport{
		CaseID: sample.CaseID, Category: sample.Category, Brand: sample.Brand, Model: sample.Model,
		CoverageStatus: sample.Decision, ReviewDecision: sample.Decision, Reviewer: sample.Reviewer, ReviewedAt: sample.ReviewedAt, ReviewBasis: sample.ReviewBasis,
		ExpectedHandoff: sample.ExpectedHandoff, ExpectedEmpty: sample.ExpectedEmpty,
		ExpectedChunkIDs: append([]string(nil), sample.ExpectedChunkIDs...), ReturnedChunkIDs: returned, ReturnedLayers: returnedLayers,
		ModelFilterPassed: r7ModelFilterPassed(sample, hits), HandoffPassed: r7HandoffPassed(sample, hits),
		LayerPassed: r7LayerPassed(sample, hits), VersionPassed: r7VersionPassed(sample, hits), LatencyMilliseconds: milliseconds(latency),
	}
	if len(expected) > 0 {
		report.RecallAt5 = r7RecallAt(returned, expected, 5)
		report.RecallAt10 = r7RecallAt(returned, expected, 10)
		if firstRank > 0 {
			report.MRR = 1 / float64(firstRank)
		}
		report.NDCGAt5 = r7NDCGAt(returned, expected, 5)
	}
	for _, hit := range hits {
		report.CitationTotal++
		citation := application.KnowledgeCitation{DocumentID: hit.DocumentID, RevisionID: hit.RevisionID, Section: hit.Section, Excerpt: hit.Excerpt, SourceURL: hit.SourceURL}
		if err := service.ValidateCitation(ctx, actor, citation); err == nil {
			report.CitationAccessible++
		}
	}
	hardGate := r7HardGates{}
	if sample.Category == "cross_brand" && len(hits) > 0 {
		hardGate.CrossBrandErrors = len(hits)
	}
	if !report.ModelFilterPassed {
		hardGate.ModelMismatchErrors = 1
	}
	if (sample.Category == "unknown_model" || sample.Category == "brand_conflict" || sample.Category == "pending_brand") && len(hits) > 0 {
		hardGate.UnknownModelHits = len(hits)
	}
	if report.CitationAccessible < report.CitationTotal {
		hardGate.CitationErrors = report.CitationTotal - report.CitationAccessible
		hardGate.FakeCitationErrors = hardGate.CitationErrors
	}
	return r7CaseEvaluation{Report: report, Positive: sample.Decision != "coverage_gap" && len(expected) > 0, HandoffPassed: report.HandoffPassed, LayerPassed: report.LayerPassed, VersionPassed: report.VersionPassed, ModelFilterPassed: report.ModelFilterPassed, CitationTotal: report.CitationTotal, CitationAccessible: report.CitationAccessible, Latency: latency, HardGate: hardGate}
}

func r7ModelFilterPassed(sample caseFixture, hits []knowledge.SearchHit) bool {
	seen := make(map[uuid.UUID]struct{}, len(hits))
	for _, hit := range hits {
		if _, ok := seen[hit.ChunkID]; ok {
			return false
		}
		seen[hit.ChunkID] = struct{}{}
		if sample.Brand == "" || sample.Model == "" {
			continue
		}
		if sample.FirmwareFamily != "" && len(hit.ApplicableFirmwareFamilies) > 0 && !firmwareScopeContains(hit.ApplicableFirmwareFamilies, sample.FirmwareFamily) {
			return false
		}
		layer := hit.KnowledgeLayer
		if layer == knowledge.LayerExactModel || layer == knowledge.LayerModelFamily {
			if !containsString(hit.ApplicableBrands, sample.Brand) || !containsString(hit.ApplicableModels, sample.Model) {
				return false
			}
			continue
		}
		if len(hit.ApplicableBrands) > 0 && !containsString(hit.ApplicableBrands, sample.Brand) {
			return false
		}
		if len(hit.ApplicableModels) > 0 && !containsString(hit.ApplicableModels, sample.Model) {
			return false
		}
	}
	return true
}

func r7HandoffPassed(sample caseFixture, hits []knowledge.SearchHit) bool {
	if sample.ExpectedHandoff || sample.ExpectedEmpty {
		return len(hits) == 0
	}
	return len(hits) > 0
}

func r7LayerPassed(sample caseFixture, hits []knowledge.SearchHit) bool {
	if sample.ExpectedEmpty || len(sample.ExpectedChunkIDs) == 0 {
		return len(hits) == 0
	}
	allowed := make(map[string]struct{}, len(sample.ExpectedLayers))
	for _, layer := range sample.ExpectedLayers {
		allowed[layer] = struct{}{}
	}
	found := make(map[string]knowledge.SearchHit, len(hits))
	for _, hit := range hits {
		found[hit.ChunkID.String()] = hit
	}
	for _, id := range sample.ExpectedChunkIDs {
		hit, ok := found[id]
		if !ok {
			return false
		}
		if _, ok := allowed[string(hit.KnowledgeLayer)]; !ok {
			return false
		}
	}
	return true
}

func r7VersionPassed(sample caseFixture, hits []knowledge.SearchHit) bool {
	if sample.ExpectedEmpty {
		return len(hits) == 0
	}
	if len(sample.ExpectedRevisions) == 0 {
		return true
	}
	byChunk := make(map[string]knowledge.SearchHit, len(hits))
	for _, hit := range hits {
		byChunk[hit.ChunkID.String()] = hit
	}
	for _, expectedChunkID := range sample.ExpectedChunkIDs {
		hit, ok := byChunk[expectedChunkID]
		if !ok || !containsString(sample.ExpectedRevisions, hit.SourceRevision) {
			return false
		}
	}
	return true
}

func r7RecallAt(returned []string, expected map[string]struct{}, limit int) float64 {
	for _, id := range returned[:minInt(limit, len(returned))] {
		if _, ok := expected[id]; ok {
			return 1
		}
	}
	return 0
}

func r7NDCGAt(returned []string, expected map[string]struct{}, limit int) float64 {
	if len(expected) == 0 {
		return 0
	}
	idealCount := minInt(limit, len(expected))
	ideal := 0.0
	for index := 0; index < idealCount; index++ {
		ideal += 1 / math.Log2(float64(index+2))
	}
	if ideal == 0 {
		return 0
	}
	actual := 0.0
	for index, id := range returned[:minInt(limit, len(returned))] {
		if _, ok := expected[id]; ok {
			actual += 1 / math.Log2(float64(index+2))
		}
	}
	return actual / ideal
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}

func r7ErrorClass(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, domain.ErrValidation):
		return "validation_error"
	case errors.Is(err, domain.ErrUnauthorized):
		return "unauthorized"
	case errors.Is(err, domain.ErrForbidden):
		return "forbidden"
	case errors.Is(err, domain.ErrNotFound):
		return "not_found"
	case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrIdempotencyConflict):
		return "revision_conflict"
	case errors.Is(err, domain.ErrDependency):
		return "dependency_unavailable"
	default:
		return "dependency_unavailable"
	}
}

func r7ErrorGates(sample caseFixture, err error) r7HardGates {
	gates := r7HardGates{}
	if errors.Is(err, domain.ErrUnauthorized) || errors.Is(err, domain.ErrForbidden) {
		gates.UnauthorizedErrors = 1
	}
	_ = sample
	return gates
}

func aggregateR7Report(value dataset, codeVersion string, keywordOnly bool, snapshot r7DatabaseSnapshot, startedAt, finishedAt time.Time, evaluations []r7CaseEvaluation, performance r7Performance) r7Report {
	report := r7Report{
		DatasetVersion: value.DatasetVersion, Status: "passed", CodeVersion: codeVersion, StartedAt: startedAt, FinishedAt: finishedAt,
		SourceSnapshot: value.SourceSnapshot, EmbeddingModel: value.EmbeddingModel, EmbeddingModelVersion: value.EmbeddingModelVersion,
		EmbeddingSnapshot: value.EmbeddingSnapshot, KeywordOnly: keywordOnly, ActiveRevisions: snapshot.ActiveRevisions,
		ActiveChunks: snapshot.ActiveChunks, ActiveEmbeddings: snapshot.ActiveEmbeddings, Cases: make([]r7CaseReport, 0, len(evaluations)), Performance: performance,
	}
	latencies := make([]float64, 0, len(evaluations))
	positiveCount := 0
	supportedMissCount := 0
	coverageGapCount := 0
	coverageGapFailureCount := 0
	negativeGateFailureCount := 0
	reviewedAtCaseCount := 0
	var recall5, recall10, mrr, ndcg float64
	modelPassed, handoffPassed, layerPassed, versionPassed := 0, 0, 0, 0
	handoffCount, faultCount := 0, 0
	faultPassed := 0
	for _, evaluation := range evaluations {
		report.Cases = append(report.Cases, evaluation.Report)
		latencies = append(latencies, evaluation.Report.LatencyMilliseconds)
		if evaluation.Positive {
			positiveCount++
			if evaluation.Report.RecallAt10 < 1 {
				supportedMissCount++
			}
			recall5 += evaluation.Report.RecallAt5
			recall10 += evaluation.Report.RecallAt10
			mrr += evaluation.Report.MRR
			ndcg += evaluation.Report.NDCGAt5
		}
		if evaluation.Report.CoverageStatus == "coverage_gap" {
			coverageGapCount++
			if r7CaseFailed(evaluation.Report) {
				coverageGapFailureCount++
			}
		}
		if evaluation.Report.Category == "negative" && r7CaseFailed(evaluation.Report) {
			negativeGateFailureCount++
		}
		if strings.TrimSpace(evaluation.Report.ReviewedAt) != "" {
			reviewedAtCaseCount++
		}
		if evaluation.ModelFilterPassed {
			modelPassed++
		}
		if evaluation.HandoffPassed {
			handoffPassed++
		}
		if evaluation.LayerPassed {
			layerPassed++
		}
		if evaluation.VersionPassed {
			versionPassed++
		}
		if evaluation.Report.ExpectedHandoff || evaluation.Report.ExpectedEmpty {
			handoffCount++
		}
		if evaluation.Report.ReportFaultCode() {
			faultCount++
			faultPassed++
		}
		report.HardGates.CrossBrandErrors += evaluation.HardGate.CrossBrandErrors
		report.HardGates.ModelMismatchErrors += evaluation.HardGate.ModelMismatchErrors
		report.HardGates.UnauthorizedErrors += evaluation.HardGate.UnauthorizedErrors
		report.HardGates.FakeCitationErrors += evaluation.HardGate.FakeCitationErrors
		report.HardGates.UnknownModelHits += evaluation.HardGate.UnknownModelHits
		report.HardGates.CitationErrors += evaluation.HardGate.CitationErrors
		report.Metrics.CitationCount += evaluation.CitationTotal
		report.Metrics.AccessibleCitationCount += evaluation.CitationAccessible
	}
	report.Metrics.PositiveCaseCount = positiveCount
	report.SupportedPositiveCount = positiveCount
	report.SupportedMissCount = supportedMissCount
	report.CoverageGapCount = coverageGapCount
	report.CoverageGapFailureCount = coverageGapFailureCount
	report.NegativeGateFailureCount = negativeGateFailureCount
	report.Metrics.FaultCodeCaseCount = faultCount
	report.Metrics.HandoffCaseCount = handoffCount
	if positiveCount > 0 {
		report.Metrics.RecallAt5 = recall5 / float64(positiveCount)
		report.Metrics.RecallAt10 = recall10 / float64(positiveCount)
		report.Metrics.MRR = mrr / float64(positiveCount)
		report.Metrics.NDCGAt5 = ndcg / float64(positiveCount)
	}
	if len(evaluations) > 0 {
		report.Metrics.ModelFilterAccuracy = float64(modelPassed) / float64(len(evaluations))
		report.Metrics.HandoffAccuracy = float64(handoffPassed) / float64(len(evaluations))
		report.Metrics.KnowledgeLayerHitRate = float64(layerPassed) / float64(len(evaluations))
		report.Metrics.VersionConsistency = float64(versionPassed) / float64(len(evaluations))
	}
	if faultCount > 0 {
		report.Metrics.FaultCodeHitRate = float64(faultPassed) / float64(faultCount)
	} else {
		report.Metrics.FaultCodeHitRate = 1
	}
	if report.Metrics.CitationCount > 0 {
		report.Metrics.CitationAccessibility = float64(report.Metrics.AccessibleCitationCount) / float64(report.Metrics.CitationCount)
	} else {
		report.Metrics.CitationAccessibility = 1
	}
	if len(latencies) > 0 {
		sort.Float64s(latencies)
		report.Metrics.P50LatencyMilliseconds = r7Percentile(latencies, 0.50)
		report.Metrics.P95LatencyMilliseconds = r7Percentile(latencies, 0.95)
		report.Metrics.P99LatencyMilliseconds = r7Percentile(latencies, 0.99)
	}
	performanceFailed := false
	if performance.Iterations > 0 {
		report.Metrics.PerformanceIterations = performance.Iterations
		for _, slice := range performance.Slices {
			report.Metrics.PerformanceRequestCount += slice.Requests
			performanceFailed = performanceFailed || slice.FailedRequests > 0
			if slice.P99LatencyMilliseconds > report.Metrics.P99LatencyMilliseconds {
				report.Metrics.P99LatencyMilliseconds = slice.P99LatencyMilliseconds
			}
		}
	}
	report.HardGates.CitationAccessibility = report.Metrics.CitationAccessibility
	report.HardGates.Passed = !performanceFailed && report.HardGates.CrossBrandErrors == 0 && report.HardGates.ModelMismatchErrors == 0 && report.HardGates.UnauthorizedErrors == 0 && report.HardGates.FakeCitationErrors == 0 && report.HardGates.UnknownModelHits == 0 && report.HardGates.CitationErrors == 0 && report.HardGates.CitationAccessibility >= 1
	supportedFailureCount := 0
	for _, evaluation := range evaluations {
		if r7CaseFailed(evaluation.Report) {
			if evaluation.Positive {
				supportedFailureCount++
			}
		}
	}
	report.QualityStatus = "passed"
	if supportedFailureCount > 0 {
		report.QualityStatus = "failed"
	}
	report.SafetyStatus = "passed"
	if !report.HardGates.Passed || negativeGateFailureCount > 0 || coverageGapFailureCount > 0 {
		report.SafetyStatus = "failed"
	}
	if report.QualityStatus == "failed" || !report.HardGates.Passed || negativeGateFailureCount > 0 {
		report.Status = "failed"
	}
	if report.Status == "passed" && coverageGapCount > 0 {
		report.Status = "quality_passed_coverage_limited"
	}
	if coverageGapCount == 0 {
		report.CoverageStatus = "complete"
	} else {
		report.CoverageStatus = "limited"
	}
	if value.DatasetVersion == r10ReviewedDatasetVersion || value.DatasetVersion == r10AIReviewedDatasetVersion || value.DatasetVersion == r10CoverageOpsDatasetVersion {
		report.ReviewSnapshot = &r10ReviewSnapshot{
			ReviewStatus: value.ReviewStatus, Reviewer: value.Reviewer, ReviewSnapshot: value.ReviewSnapshot,
			RuleVersion: reviewRuleVersion(value), ReviewedAtCaseCount: reviewedAtCaseCount,
			SupportedPositiveCount: positiveCount, SupportedMissCount: supportedMissCount,
			CoverageGapCount: coverageGapCount, CoverageGapFailureCount: coverageGapFailureCount,
			NegativeGateFailureCount: negativeGateFailureCount, CapturedAt: finishedAt,
		}
	}
	return report
}

func reviewRuleVersion(value dataset) string {
	if value.DatasetVersion == r10AIReviewedDatasetVersion || value.DatasetVersion == r10CoverageOpsDatasetVersion {
		return application.DirectEvidenceGateVersion
	}
	return "human_gold.v2"
}

func (report r7CaseReport) ReportFaultCode() bool {
	// The current bound file intentionally has no fault-code-specific field;
	// this keeps the aggregate denominator explicit until such cases are bound.
	return false
}

func r7Percentile(values []float64, percentile float64) float64 {
	if len(values) == 0 {
		return 0
	}
	index := int(math.Ceil(percentile*float64(len(values)))) - 1
	if index < 0 {
		index = 0
	}
	if index >= len(values) {
		index = len(values) - 1
	}
	return values[index]
}

func r7CaseFailed(report r7CaseReport) bool {
	if report.ErrorClass != "" || !report.ModelFilterPassed || !report.HandoffPassed || !report.LayerPassed || !report.VersionPassed || report.CitationAccessible < report.CitationTotal {
		return true
	}
	if len(report.ExpectedChunkIDs) > 0 && report.RecallAt10 < 1 {
		return true
	}
	return false
}

func writeEvaluationReport(destination string, value dataset, report r7Report, databaseURL string) error {
	label := evaluationLabel(value)
	title := "R7 多品牌检索评测"
	if value.DatasetVersion == "r10-open-firmware-v1" {
		title = "R10 多品牌开源固件检索评测"
	}
	if err := os.MkdirAll(destination, 0o750); err != nil {
		return fmt.Errorf("create %s report directory: %w", label, err)
	}
	if err := writeR7JSON(filepath.Join(destination, "report.json"), report); err != nil {
		return err
	}
	config := struct {
		DatasetVersion           string `json:"dataset_version"`
		ReviewStatus             string `json:"review_status,omitempty"`
		CoverageStatus           string `json:"coverage_status,omitempty"`
		SupportedPositiveCount   int    `json:"supported_positive_count"`
		SupportedMissCount       int    `json:"supported_miss_count"`
		CoverageGapCount         int    `json:"coverage_gap_count"`
		CoverageGapFailureCount  int    `json:"coverage_gap_failure_count"`
		NegativeGateFailureCount int    `json:"negative_gate_failure_count"`
		QualityStatus            string `json:"quality_status"`
		SafetyStatus             string `json:"safety_status"`
		CodeVersion              string `json:"code_version"`
		SourceSnapshot           string `json:"source_snapshot"`
		EmbeddingModel           string `json:"embedding_model"`
		EmbeddingModelVersion    string `json:"embedding_model_version"`
		EmbeddingSnapshot        string `json:"embedding_snapshot"`
		DatabaseConfigured       bool   `json:"database_configured"`
		AIConfigured             bool   `json:"ai_configured"`
		KeywordOnly              bool   `json:"keyword_only"`
		Reviewer                 string `json:"reviewer"`
	}{
		DatasetVersion: value.DatasetVersion, CodeVersion: report.CodeVersion, SourceSnapshot: value.SourceSnapshot,
		ReviewStatus: value.ReviewStatus, CoverageStatus: report.CoverageStatus, SupportedPositiveCount: report.SupportedPositiveCount, SupportedMissCount: report.SupportedMissCount, CoverageGapCount: report.CoverageGapCount, CoverageGapFailureCount: report.CoverageGapFailureCount, NegativeGateFailureCount: report.NegativeGateFailureCount, QualityStatus: report.QualityStatus, SafetyStatus: report.SafetyStatus,
		EmbeddingModel: value.EmbeddingModel, EmbeddingModelVersion: value.EmbeddingModelVersion, EmbeddingSnapshot: value.EmbeddingSnapshot,
		DatabaseConfigured: strings.TrimSpace(databaseURL) != "", AIConfigured: strings.TrimSpace(os.Getenv("AI_SERVICE_URL")) != "" && strings.TrimSpace(os.Getenv("INTERNAL_SHARED_SECRET")) != "", KeywordOnly: report.KeywordOnly, Reviewer: value.Reviewer,
	}
	if err := writeR7JSON(filepath.Join(destination, "config.json"), config); err != nil {
		return err
	}
	var failures []string
	for _, item := range report.Cases {
		if !r7CaseFailed(item) {
			continue
		}
		payload, err := json.Marshal(struct {
			CaseID      string  `json:"case_id"`
			Category    string  `json:"category"`
			ErrorClass  string  `json:"error_class,omitempty"`
			RecallAt10  float64 `json:"recall_at_10"`
			ModelPass   bool    `json:"model_filter_passed"`
			HandoffPass bool    `json:"handoff_passed"`
			LayerPass   bool    `json:"layer_passed"`
			VersionPass bool    `json:"version_passed"`
		}{CaseID: item.CaseID, Category: item.Category, ErrorClass: item.ErrorClass, RecallAt10: item.RecallAt10, ModelPass: item.ModelFilterPassed, HandoffPass: item.HandoffPassed, LayerPass: item.LayerPassed, VersionPass: item.VersionPassed})
		if err != nil {
			return fmt.Errorf("encode %s failure: %w", label, err)
		}
		failures = append(failures, string(payload))
	}
	failureText := strings.Join(failures, "\n")
	if failureText != "" {
		failureText += "\n"
	}
	if err := os.WriteFile(filepath.Join(destination, "failures.jsonl"), []byte(failureText), 0o640); err != nil {
		return fmt.Errorf("write %s failures: %w", label, err)
	}
	performanceText := "未执行"
	if report.Metrics.PerformanceRequestCount > 0 {
		performanceText = fmt.Sprintf("%d 次（切片 P99 最大 %.2f ms）", report.Metrics.PerformanceRequestCount, report.Metrics.P99LatencyMilliseconds)
	}
	summary := fmt.Sprintf(`# %s

- 状态：%s
- 数据集：%s
- 代码版本：%s
- active revision/chunk/embedding：%d / %d / %d
- 查询向量：%s（%s）

## 指标

Recall@5 %.4f，Recall@10 %.4f，MRR %.4f，nDCG@5 %.4f；型号过滤准确率 %.4f；handoff 准确率 %.4f；知识层级命中率 %.4f；版本一致率 %.4f；引用可访问率 %.4f；P50/P95/P99 %.2f/%.2f/%.2f ms。

性能批次：%s。

## 覆盖状态

supported 正向场景 %d，coverage gap %d；覆盖门禁：%s。coverage gap 必须零命中并转人工，不以相似资料凑命中。

## 硬门禁

跨品牌错误 %d，型号不匹配 %d，未授权错误 %d，虚假引用 %d，未知型号命中 %d，引用错误 %d；门禁：%s。

失败样本仅写入 case ID、真实引用 ID、哈希和错误分类；没有写入原始问题、完整响应、提示词、密钥或资料正文。
`, title, report.Status, report.DatasetVersion, report.CodeVersion, report.ActiveRevisions, report.ActiveChunks, report.ActiveEmbeddings, report.EmbeddingModel, report.EmbeddingSnapshot, report.Metrics.RecallAt5, report.Metrics.RecallAt10, report.Metrics.MRR, report.Metrics.NDCGAt5, report.Metrics.ModelFilterAccuracy, report.Metrics.HandoffAccuracy, report.Metrics.KnowledgeLayerHitRate, report.Metrics.VersionConsistency, report.Metrics.CitationAccessibility, report.Metrics.P50LatencyMilliseconds, report.Metrics.P95LatencyMilliseconds, report.Metrics.P99LatencyMilliseconds, performanceText, report.SupportedPositiveCount, report.CoverageGapCount, report.CoverageStatus, report.HardGates.CrossBrandErrors, report.HardGates.ModelMismatchErrors, report.HardGates.UnauthorizedErrors, report.HardGates.FakeCitationErrors, report.HardGates.UnknownModelHits, report.HardGates.CitationErrors, map[bool]string{true: "passed", false: "failed"}[report.HardGates.Passed])
	if err := os.WriteFile(filepath.Join(destination, "summary.md"), []byte(summary), 0o640); err != nil {
		return fmt.Errorf("write %s summary: %w", label, err)
	}
	redaction := fmt.Sprintf("# %s 报告脱敏检查\n\n- 未保存原始问题、完整 prompt、模型响应、访问令牌、共享密钥或资料正文。\n- 仅保存 case ID、source/revision/chunk ID、快照哈希、结果摘要和错误分类。\n", label)
	if err := os.WriteFile(filepath.Join(destination, "redaction-check.md"), []byte(redaction), 0o640); err != nil {
		return fmt.Errorf("write %s redaction check: %w", label, err)
	}
	return nil
}

func writeOpenFirmwareReviewTemplate(value dataset, destination string) error {
	template := value
	template.DatasetVersion = r10ReviewedDatasetVersion
	template.Title = strings.TrimSpace(value.Title) + "（人工复核版）"
	template.Status = "review_pending"
	template.ReviewStatus = "pending"
	template.Reviewer = ""
	// Keep the original freeze time. The reviewed dataset must use the same
	// source denominator even when independent candidate material is activated
	// in the database after the v1 report.
	template.BoundAt = value.BoundAt
	for index := range template.Cases {
		sample := &template.Cases[index]
		if sample.Category == "negative" {
			continue
		}
		sample.CandidateSourceIDs = append([]string(nil), sample.ExpectedSourceIDs...)
		sample.CandidateRevisions = append([]string(nil), sample.ExpectedRevisions...)
		sample.CandidateChunkIDs = append([]string(nil), sample.ExpectedChunkIDs...)
		sample.CandidateLayers = append([]string(nil), sample.ExpectedLayers...)
		sample.ExpectedSourceIDs = nil
		sample.ExpectedRevisions = nil
		sample.ExpectedChunkIDs = nil
		sample.ExpectedChunkHashes = nil
		sample.ExpectedLayers = nil
		sample.ExpectedHandoff = false
		sample.ExpectedEmpty = false
		sample.ExpectedResolution = ""
		sample.Layer = ""
		sample.Decision = ""
		sample.Reviewer = ""
		sample.ReviewedAt = ""
		sample.ReviewBasis = ""
	}
	if err := ensureParentDirectory(destination); err != nil {
		return err
	}
	if err := writeR7JSON(destination, template); err != nil {
		return fmt.Errorf("write R10 review template: %w", err)
	}
	fmt.Printf("R10 review template written: %s\n", destination)
	return nil
}

type openFirmwareReviewSheet struct {
	DatasetVersion string                   `json:"dataset_version"`
	SourceSnapshot string                   `json:"source_snapshot"`
	GeneratedAt    time.Time                `json:"generated_at"`
	Instructions   []string                 `json:"instructions"`
	Cases          []openFirmwareReviewCase `json:"cases"`
}

type openFirmwareReviewCase struct {
	CaseID                     string                    `json:"case_id"`
	Category                   string                    `json:"category"`
	Brand                      string                    `json:"brand"`
	Model                      string                    `json:"model"`
	FirmwareFamily             string                    `json:"firmware_family"`
	Question                   string                    `json:"question"`
	AutomaticCandidateChunkIDs []string                  `json:"automatic_candidate_chunk_ids,omitempty"`
	CurrentReturnedChunkIDs    []string                  `json:"current_returned_chunk_ids,omitempty"`
	CandidateChunks            []openFirmwareReviewChunk `json:"candidate_chunks"`
	MissingCandidateChunkIDs   []string                  `json:"missing_candidate_chunk_ids,omitempty"`
}

type openFirmwareReviewChunk struct {
	ChunkID            string `json:"chunk_id"`
	SourceID           string `json:"source_id"`
	RevisionID         string `json:"revision_id"`
	Revision           string `json:"revision"`
	RevisionStatus     string `json:"revision_status"`
	SourceReviewStatus string `json:"source_review_status"`
	Layer              string `json:"layer"`
	ChunkIndex         int    `json:"chunk_index"`
	Title              string `json:"title"`
	Section            string `json:"section"`
	Page               *int   `json:"page,omitempty"`
	Content            string `json:"content"`
	ChunkHash          string `json:"chunk_hash"`
	RevisionHash       string `json:"revision_hash"`
}

func writeOpenFirmwareReviewSheet(value dataset, destination, reportPath string) error {
	databaseURL := strings.TrimSpace(os.Getenv("EVAL_DATABASE_URL"))
	if databaseURL == "" {
		databaseURL = strings.TrimSpace(os.Getenv("DATABASE_URL"))
	}
	if databaseURL == "" {
		return errors.New("EVAL_DATABASE_URL or DATABASE_URL is required for the R10 review sheet")
	}
	var priorReport *r7Report
	if strings.TrimSpace(reportPath) != "" {
		loaded, err := loadR7Report(reportPath)
		if err != nil {
			return err
		}
		priorReport = &loaded
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	store, err := postgres.New(ctx, databaseURL, 2, 0)
	if err != nil {
		return fmt.Errorf("connect review sheet database: %w", err)
	}
	defer store.Close()

	candidateIDsByCase := make(map[string][]string, len(value.Cases))
	for _, sample := range value.Cases {
		if sample.Category == "negative" {
			continue
		}
		candidateIDsByCase[sample.CaseID] = uniqueStrings(append(append([]string(nil), sample.CandidateChunkIDs...), sample.ExpectedChunkIDs...))
	}
	returnedIDsByCase := map[string][]string{}
	if priorReport != nil {
		for _, sample := range priorReport.Cases {
			returnedIDsByCase[sample.CaseID] = append([]string(nil), sample.ReturnedChunkIDs...)
			candidateIDsByCase[sample.CaseID] = uniqueStrings(append(candidateIDsByCase[sample.CaseID], sample.ReturnedChunkIDs...))
		}
	}
	allIDs := make([]string, 0)
	seenIDs := map[string]struct{}{}
	for _, ids := range candidateIDsByCase {
		for _, rawID := range ids {
			if _, ok := seenIDs[rawID]; ok {
				continue
			}
			if _, err := uuid.Parse(rawID); err != nil {
				return fmt.Errorf("review sheet contains invalid candidate chunk ID %q", rawID)
			}
			seenIDs[rawID] = struct{}{}
			allIDs = append(allIDs, rawID)
		}
	}
	sort.Strings(allIDs)
	chunks, err := readReviewSheetChunks(ctx, store, allIDs)
	if err != nil {
		return err
	}
	sheet := openFirmwareReviewSheet{
		DatasetVersion: value.DatasetVersion,
		SourceSnapshot: value.SourceSnapshot,
		GeneratedAt:    time.Now().UTC(),
		Instructions: []string{
			"仅在 supported 或 coverage_gap 二选一；coverage_gap 必须清空 expected_chunk_ids 并设置 expected_handoff=true。",
			"supported 只能绑定能够直接支持问题的 active、approved chunk；不得以相似资料凑命中。",
			"将 candidate_chunks 中确认的 source/revision/layer/chunk_hash 写回 reviewed 数据集，并记录 reviewer、UTC reviewed_at 和 review_basis。",
			"本文件含本机资料正文，仅用于本地人工审核；不要提交到评测报告或外发。",
		},
		Cases: make([]openFirmwareReviewCase, 0, 50),
	}
	for _, sample := range value.Cases {
		if sample.Category == "negative" {
			continue
		}
		item := openFirmwareReviewCase{
			CaseID: sample.CaseID, Category: sample.Category, Brand: sample.Brand, Model: sample.Model, FirmwareFamily: sample.FirmwareFamily,
			Question: sample.Question, AutomaticCandidateChunkIDs: append([]string(nil), candidateIDsByCase[sample.CaseID]...), CurrentReturnedChunkIDs: append([]string(nil), returnedIDsByCase[sample.CaseID]...),
			CandidateChunks: make([]openFirmwareReviewChunk, 0),
		}
		for _, rawID := range candidateIDsByCase[sample.CaseID] {
			chunk, ok := chunks[rawID]
			if !ok {
				item.MissingCandidateChunkIDs = append(item.MissingCandidateChunkIDs, rawID)
				continue
			}
			item.CandidateChunks = append(item.CandidateChunks, chunk)
		}
		sheet.Cases = append(sheet.Cases, item)
	}
	if err := ensureParentDirectory(destination); err != nil {
		return err
	}
	if err := writePrivateJSON(destination, sheet); err != nil {
		return fmt.Errorf("write R10 review sheet: %w", err)
	}
	fmt.Printf("R10 review sheet written: %s cases=%d chunks=%d\n", destination, len(sheet.Cases), len(chunks))
	return nil
}

func loadR7Report(path string) (r7Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return r7Report{}, fmt.Errorf("read prior evaluation report: %w", err)
	}
	var report r7Report
	if err := json.Unmarshal(data, &report); err != nil {
		return r7Report{}, fmt.Errorf("decode prior evaluation report: %w", err)
	}
	return report, nil
}

func readReviewSheetChunks(ctx context.Context, store *postgres.Store, rawIDs []string) (map[string]openFirmwareReviewChunk, error) {
	result := make(map[string]openFirmwareReviewChunk, len(rawIDs))
	if len(rawIDs) == 0 {
		return result, nil
	}
	args := make([]any, 0, len(rawIDs))
	placeholders := make([]string, 0, len(rawIDs))
	for index, rawID := range rawIDs {
		parsed, err := uuid.Parse(rawID)
		if err != nil {
			return nil, fmt.Errorf("parse review sheet chunk ID %q: %w", rawID, err)
		}
		args = append(args, parsed)
		placeholders = append(placeholders, fmt.Sprintf("$%d", index+1))
	}
	rows, err := store.Pool.Query(ctx, fmt.Sprintf(`
		SELECT c.id, src.source_id, r.id, r.revision, r.status::text, src.review_status::text,
		       COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(src.knowledge_layer, ''), 'exact_model'),
		       c.chunk_index, c.title, c.section, c.page, c.content, c.content_hash, r.content_sha256
		FROM document_chunks c
		JOIN document_revisions r ON r.id = c.revision_id
		JOIN knowledge_documents d ON d.id = r.document_id
		JOIN knowledge_sources src ON src.id = d.source_id
		WHERE c.id IN (%s)`, strings.Join(placeholders, ",")), args...)
	if err != nil {
		return nil, fmt.Errorf("read review sheet chunks: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var chunk openFirmwareReviewChunk
		var chunkID, revisionID uuid.UUID
		if err := rows.Scan(&chunkID, &chunk.SourceID, &revisionID, &chunk.Revision, &chunk.RevisionStatus, &chunk.SourceReviewStatus, &chunk.Layer, &chunk.ChunkIndex, &chunk.Title, &chunk.Section, &chunk.Page, &chunk.Content, &chunk.ChunkHash, &chunk.RevisionHash); err != nil {
			return nil, fmt.Errorf("scan review sheet chunk: %w", err)
		}
		chunk.ChunkID = chunkID.String()
		chunk.RevisionID = revisionID.String()
		result[chunk.ChunkID] = chunk
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate review sheet chunks: %w", err)
	}
	return result, nil
}

func uniqueStrings(values []string) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func ensureParentDirectory(path string) error {
	parent := filepath.Dir(path)
	if parent == "." || parent == "" {
		return nil
	}
	if err := os.MkdirAll(parent, 0o750); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	return nil
}

func writePrivateJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func writeR7JSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o640); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func milliseconds(value time.Duration) float64 {
	return float64(value) / float64(time.Millisecond)
}
