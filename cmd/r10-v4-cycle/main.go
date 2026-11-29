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
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/ai"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/minio"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/postgres"
	riveradapter "github.com/zhoujianlin/DeviceCopilot/internal/adapters/river"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform/config"
)

const (
	defaultBaseDataset = "eval/multibrand/r10-open-firmware-v3-ai-reviewed.json"
	defaultPolicy      = "data/source-registry/official-upstreams.json"
	defaultV4Dataset   = "eval/multibrand/r10-open-firmware-v4-coverage-ops.json"
	defaultReportRoot  = "eval/reports/generated/r10-open-firmware-v4-coverage-ops"
	defaultRawRoot     = "raw-materials/r10-v4"
	defaultMaxCases    = 3
	defaultMaxRevision = 16
	defaultWaitSeconds = 180
	defaultPerformance = 1000
)

type coverageDataset struct {
	DatasetVersion        string         `json:"dataset_version"`
	Title                 string         `json:"title"`
	Status                string         `json:"status"`
	ReviewStatus          string         `json:"review_status,omitempty"`
	MinimumModelSlices    int            `json:"minimum_model_slices"`
	MinimumBrands         int            `json:"minimum_brands"`
	Reviewer              string         `json:"reviewer"`
	SourceSnapshot        string         `json:"source_snapshot"`
	ReviewSnapshot        string         `json:"review_snapshot,omitempty"`
	EmbeddingModel        string         `json:"embedding_model"`
	EmbeddingModelVersion string         `json:"embedding_model_version"`
	EmbeddingSnapshot     string         `json:"embedding_snapshot"`
	BoundAt               string         `json:"bound_at"`
	Cases                 []coverageCase `json:"cases"`
}

type coverageCase struct {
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

type coverageReviewRecord struct {
	CaseID              string   `json:"case_id"`
	Decision            string   `json:"decision"`
	ReviewedAt          string   `json:"reviewed_at"`
	ReviewBasis         string   `json:"review_basis"`
	EvidenceType        string   `json:"evidence_type"`
	MissingEvidence     []string `json:"missing_evidence,omitempty"`
	DirectEvidenceRule  string   `json:"direct_evidence_rule"`
	CandidateCount      int      `json:"candidate_count"`
	SelectedSourceIDs   []string `json:"selected_source_ids,omitempty"`
	SelectedRevisions   []string `json:"selected_revisions,omitempty"`
	SelectedChunkIDs    []string `json:"selected_chunk_ids,omitempty"`
	SelectedChunkHashes []string `json:"selected_chunk_hashes,omitempty"`
	SelectedLayers      []string `json:"selected_layers,omitempty"`
	BlockerCode         string   `json:"blocker_code,omitempty"`
	InputHash           string   `json:"input_hash"`
}

type coverageReviewArtifact struct {
	SchemaVersion      string                 `json:"schema_version"`
	Reviewer           string                 `json:"reviewer"`
	RuleVersion        string                 `json:"rule_version"`
	RunID              string                 `json:"run_id"`
	InitiatedBy        string                 `json:"initiated_by,omitempty"`
	GeneratedAt        time.Time              `json:"generated_at"`
	InputDataset       string                 `json:"input_dataset"`
	SourceSnapshot     string                 `json:"source_snapshot"`
	ExternalProcessing bool                   `json:"external_processing"`
	Cases              []coverageReviewRecord `json:"cases"`
}

type coverageCaseState struct {
	CaseID             string
	Brand              string
	Model              string
	FirmwareFamily     string
	RiskLevel          string
	EvidenceType       string
	CandidateCount     int
	CandidateSourceIDs []string
	Status             string
	BlockerCode        string
	Question           string `json:"-"`
	Excerpt            string `json:"-"`
}

type registeredCandidate struct {
	SourceID   string
	RevisionID uuid.UUID
	Created    bool
}

type cycleOptions struct {
	BaseDataset     string
	PolicyPath      string
	DatasetOutput   string
	ReportRoot      string
	RawRoot         string
	ActorID         string
	MaxCandidates   int
	MaxNewRevisions int
	WaitSeconds     int
	Performance     int
	DryRun          bool
}

func main() {
	options := cycleOptions{}
	flag.StringVar(&options.BaseDataset, "base-dataset", defaultBaseDataset, "frozen R10 v3 dataset")
	flag.StringVar(&options.PolicyPath, "policy", defaultPolicy, "official upstream policy")
	flag.StringVar(&options.DatasetOutput, "dataset-output", defaultV4Dataset, "R10 v4 dataset output")
	flag.StringVar(&options.ReportRoot, "report-root", defaultReportRoot, "R10 v4 report root")
	flag.StringVar(&options.RawRoot, "raw-root", strings.TrimSpace(os.Getenv("R10_V4_RAW_ROOT")), "ignored local raw-material root")
	flag.StringVar(&options.ActorID, "actor-id", strings.TrimSpace(os.Getenv("R10_COVERAGE_ACTOR_ID")), "real administrator initiator UUID")
	flag.IntVar(&options.MaxCandidates, "max-candidates", defaultMaxCases, "maximum official candidates per gap")
	flag.IntVar(&options.MaxNewRevisions, "max-new-revisions", defaultMaxRevision, "maximum new revisions per cycle")
	flag.IntVar(&options.WaitSeconds, "wait-seconds", defaultWaitSeconds, "maximum wait for existing ingestion worker")
	flag.IntVar(&options.Performance, "performance-iterations", defaultPerformance, "performance requests per firmware slice")
	flag.BoolVar(&options.DryRun, "dry-run", false, "write a redacted bounded queue without connecting or fetching")
	flag.Parse()
	if options.RawRoot == "" {
		options.RawRoot = defaultRawRoot
	}
	if err := runCycle(options); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func buildV4Dataset(base coverageDataset, snapshot string, now time.Time, reviewerID uuid.UUID, hits map[string][]knowledge.SearchHit, blockers map[string]string) (coverageDataset, []coverageReviewRecord, error) {
	if strings.TrimSpace(snapshot) == "" || now.IsZero() || reviewerID == uuid.Nil {
		return coverageDataset{}, nil, errors.New("R10 v4 snapshot requires source snapshot, time, and machine reviewer")
	}
	result := cloneCoverageDataset(base)
	result.DatasetVersion = application.CoverageOpsDatasetVersion
	result.Title = strings.TrimSpace(base.Title) + "（v4 coverage ops）"
	result.Status = "bound"
	result.ReviewStatus = "ai_reviewed"
	result.Reviewer = application.LocalAIReviewerID
	result.SourceSnapshot = snapshot
	result.BoundAt = now.UTC().Format(time.RFC3339)
	records := make([]coverageReviewRecord, 0, 50)
	for index := range result.Cases {
		item := &result.Cases[index]
		if item.Category == "negative" {
			continue
		}
		direct := application.ApplyDirectEvidenceGate(item.Question, hits[item.CaseID])
		record := coverageReviewRecord{CaseID: item.CaseID, ReviewedAt: now.UTC().Format(time.RFC3339), EvidenceType: evidenceType(item.Question), DirectEvidenceRule: application.DirectEvidenceGateVersion, CandidateCount: len(hits[item.CaseID]), InputHash: caseInputHash(item, hits[item.CaseID])}
		if direct.Decision == "supported" && len(direct.Hits) > 0 {
			selected := direct.Hits[0]
			if selected.ChunkID == uuid.Nil || strings.TrimSpace(selected.SourceID) == "" || strings.TrimSpace(selected.SourceRevision) == "" || strings.TrimSpace(selected.ContentHash) == "" {
				direct.Decision = "handoff"
				direct.Reason = "direct_evidence_reference_incomplete"
			} else {
				item.Layer = string(selected.KnowledgeLayer)
				item.ExpectedResolution = "resolved"
				item.ExpectedHandoff = false
				item.ExpectedEmpty = false
				item.ExpectedSourceIDs = []string{selected.SourceID}
				item.ExpectedRevisions = []string{selected.SourceRevision}
				item.ExpectedChunkIDs = []string{selected.ChunkID.String()}
				item.ExpectedChunkHashes = []string{selected.ContentHash}
				item.ExpectedLayers = []string{string(selected.KnowledgeLayer)}
				item.CandidateSourceIDs = []string{selected.SourceID}
				item.CandidateRevisions = []string{selected.SourceRevision}
				item.CandidateChunkIDs = []string{selected.ChunkID.String()}
				item.CandidateLayers = []string{string(selected.KnowledgeLayer)}
				item.Reviewer = application.LocalAIReviewerID
				item.ReviewedAt = record.ReviewedAt
				item.Decision = "supported"
				item.ReviewBasis = "v4 local AI reviewer: direct evidence gate passed; only active approved local evidence was selected."
				record.Decision = "supported"
				record.ReviewBasis = item.ReviewBasis
				record.SelectedSourceIDs = []string{selected.SourceID}
				record.SelectedRevisions = []string{selected.SourceRevision}
				record.SelectedChunkIDs = []string{selected.ChunkID.String()}
				record.SelectedChunkHashes = []string{selected.ContentHash}
				record.SelectedLayers = []string{string(selected.KnowledgeLayer)}
				records = append(records, record)
				continue
			}
		}
		blocker := strings.TrimSpace(blockers[item.CaseID])
		if blocker == "" {
			blocker = "no_direct_evidence"
		}
		item.Layer = ""
		item.ExpectedResolution = "unresolved"
		item.ExpectedHandoff = true
		item.ExpectedEmpty = true
		item.ExpectedSourceIDs = nil
		item.ExpectedRevisions = nil
		item.ExpectedChunkIDs = nil
		item.ExpectedChunkHashes = nil
		item.ExpectedLayers = nil
		item.Reviewer = application.LocalAIReviewerID
		item.ReviewedAt = record.ReviewedAt
		item.Decision = "coverage_gap"
		item.ReviewBasis = "v4 local AI reviewer: direct evidence gate did not pass; keep coverage gap and hand off."
		record.Decision = "coverage_gap"
		record.ReviewBasis = item.ReviewBasis
		record.MissingEvidence = []string{record.EvidenceType}
		record.BlockerCode = blocker
		records = append(records, record)
	}
	reviewBytes, err := json.Marshal(records)
	if err != nil {
		return coverageDataset{}, nil, err
	}
	result.ReviewSnapshot = sha256Hex(reviewBytes)
	return result, records, nil
}

func cloneCoverageDataset(value coverageDataset) coverageDataset {
	result := value
	result.Cases = make([]coverageCase, len(value.Cases))
	for index, item := range value.Cases {
		result.Cases[index] = item
		result.Cases[index].ExpectedSourceIDs = append([]string(nil), item.ExpectedSourceIDs...)
		result.Cases[index].ExpectedRevisions = append([]string(nil), item.ExpectedRevisions...)
		result.Cases[index].ExpectedChunkIDs = append([]string(nil), item.ExpectedChunkIDs...)
		result.Cases[index].ExpectedChunkHashes = append([]string(nil), item.ExpectedChunkHashes...)
		result.Cases[index].ExpectedLayers = append([]string(nil), item.ExpectedLayers...)
		result.Cases[index].CandidateSourceIDs = append([]string(nil), item.CandidateSourceIDs...)
		result.Cases[index].CandidateRevisions = append([]string(nil), item.CandidateRevisions...)
		result.Cases[index].CandidateChunkIDs = append([]string(nil), item.CandidateChunkIDs...)
		result.Cases[index].CandidateLayers = append([]string(nil), item.CandidateLayers...)
	}
	return result
}

func buildCoverageQueue(generatedAt time.Time, snapshot string, states []coverageCaseState) application.CoverageQueue {
	inputs := make([]application.CoverageGapInput, 0, len(states))
	byCase := make(map[string]coverageCaseState, len(states))
	for _, state := range states {
		byCase[state.CaseID] = state
		inputs = append(inputs, application.CoverageGapInput{CaseID: state.CaseID, Brand: state.Brand, Model: state.Model, FirmwareFamily: state.FirmwareFamily, RiskLevel: state.RiskLevel, EvidenceType: state.EvidenceType, CandidateCount: state.CandidateCount, CandidateSourceIDs: append([]string(nil), state.CandidateSourceIDs...), Question: state.Question, Excerpt: state.Excerpt})
	}
	queue := application.NewHighRiskCoverageQueue(inputs)
	queue.GeneratedAt = generatedAt.UTC()
	queue.SourceSnapshot = snapshot
	for index := range queue.Items {
		state := byCase[queue.Items[index].CaseID]
		queue.Items[index].Status = nonEmptyOr(state.Status, "coverage_gap")
		if strings.TrimSpace(state.BlockerCode) != "" {
			queue.Items[index].BlockerCode = state.BlockerCode
		}
		queue.Items[index].CandidateCount = state.CandidateCount
		queue.Items[index].CandidateSourceIDs = append([]string(nil), state.CandidateSourceIDs...)
		if queue.Items[index].Status == "supported" {
			queue.Items[index].BlockerCode = ""
		}
	}
	return queue
}

func runCycle(options cycleOptions) error {
	if options.MaxCandidates < 1 || options.MaxCandidates > 3 || options.MaxNewRevisions < 1 || options.MaxNewRevisions > 16 || options.WaitSeconds < 0 || options.Performance < 1 || options.Performance > 10000 {
		return errors.New("R10 v4 cycle bounds are invalid")
	}
	base, err := readJSON[coverageDataset](options.BaseDataset)
	if err != nil {
		return fmt.Errorf("read v3 base dataset: %w", err)
	}
	if err := validateBaseDataset(base); err != nil {
		return err
	}
	policyBytes, err := os.ReadFile(options.PolicyPath)
	if err != nil {
		return fmt.Errorf("read official upstream policy: %w", err)
	}
	policy, err := application.ParseOfficialUpstreams(policyBytes)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	runID := now.Format("20060102T150405Z")
	reportDir := filepath.Join(options.ReportRoot, runID)
	if options.DryRun {
		states := statesFromBase(base, nil)
		queue := buildCoverageQueue(now, base.SourceSnapshot, states)
		seed, records, buildErr := buildV4Dataset(base, base.SourceSnapshot, now, application.LocalAIReviewerUUID(), nil, blockersByState(states))
		if buildErr != nil {
			return buildErr
		}
		if err := writeJSON(options.DatasetOutput, seed); err != nil {
			return err
		}
		if err := writeJSON(filepath.Join(reportDir, "ai-review.json"), coverageReviewArtifact{SchemaVersion: "r10.coverage-ops-review.v1", Reviewer: application.LocalAIReviewerID, RuleVersion: application.DirectEvidenceGateVersion, RunID: runID, InitiatedBy: "dry-run", GeneratedAt: now, InputDataset: options.BaseDataset, SourceSnapshot: base.SourceSnapshot, ExternalProcessing: false, Cases: records}); err != nil {
			return err
		}
		if err := writeJSON(filepath.Join(reportDir, "coverage-queue.json"), queue); err != nil {
			return err
		}
		fmt.Printf("R10 v4 dry-run queue written: %s targets=%d\n", filepath.Join(reportDir, "coverage-queue.json"), queue.TargetCount)
		return nil
	}
	if strings.TrimSpace(options.ActorID) == "" {
		return errors.New("--actor-id or R10_COVERAGE_ACTOR_ID is required for an automatic cycle")
	}
	initiatorID, err := uuid.Parse(strings.TrimSpace(options.ActorID))
	if err != nil {
		return fmt.Errorf("parse cycle actor: %w", err)
	}
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if err := cfg.ValidateForWorker(); err != nil {
		return fmt.Errorf("validate cycle config: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	store, err := postgres.New(ctx, cfg.DatabaseURL, cfg.DatabaseMaxConns, cfg.DatabaseMinConns)
	if err != nil {
		return fmt.Errorf("connect cycle database: %w", err)
	}
	defer store.Close()
	initiator, err := store.FindUserByID(ctx, initiatorID)
	if err != nil {
		return fmt.Errorf("load cycle administrator: %w", err)
	}
	if initiator.Role != identity.RoleAdmin || application.IsLocalAIReviewer(initiator) {
		return domain.ErrForbidden
	}
	machine, _, err := application.EnsureLocalAIReviewer(ctx, store, application.BcryptPasswordHasher{}, initiator, platform.RealClock{}, platform.RandomIDs{})
	if err != nil {
		return fmt.Errorf("ensure local AI reviewer: %w", err)
	}
	service, tools, queueClient, err := buildKnowledgeCycleDependencies(ctx, cfg, store)
	if err != nil {
		return fmt.Errorf("build cycle knowledge dependencies: %w", err)
	}
	defer queueClient.Stop(context.Background())
	fetcher, err := application.NewGitHubOfficialFetcher(application.GitHubOfficialFetcherOptions{})
	if err != nil {
		return err
	}
	states := statesFromBase(base, nil)
	registered := make([]registeredCandidate, 0, options.MaxNewRevisions)
	preflightHits := make(map[string][]knowledge.SearchHit, len(states))
	for index := range states {
		state := &states[index]
		hits, searchErr := searchCase(ctx, tools, initiator, state, time.Time{})
		if searchErr != nil {
			state.BlockerCode = "blocked_dependency"
			continue
		}
		preflightHits[state.CaseID] = hits
		state.CandidateSourceIDs = uniqueStrings(hitsSourceIDs(hits))
		state.CandidateCount = len(state.CandidateSourceIDs)
		if application.ApplyDirectEvidenceGate(state.Question, hits).Decision == "supported" {
			state.Status = "supported"
			continue
		}
		entries := matchingEntries(policy.Entries, *state)
		if len(entries) == 0 {
			state.BlockerCode = "no_allowed_candidate"
			continue
		}
		foundAllowed := false
		for _, entry := range entries {
			if len(registered) >= options.MaxNewRevisions {
				state.BlockerCode = "blocked_dependency"
				break
			}
			materials, discoverErr := fetcher.Discover(ctx, entry, application.CoverageCaseSearch{CaseID: state.CaseID, Question: state.Question, Brand: state.Brand, Model: state.Model, FirmwareFamily: state.FirmwareFamily, EvidenceType: state.EvidenceType}, options.MaxCandidates)
			if discoverErr != nil {
				state.BlockerCode = "blocked_dependency"
				continue
			}
			for _, material := range materials {
				manifest := application.BuildOfficialCandidateManifest(entry, material, application.CoverageCaseSearch{CaseID: state.CaseID, Question: state.Question, Brand: state.Brand, Model: state.Model, FirmwareFamily: state.FirmwareFamily, EvidenceType: state.EvidenceType}, runID, initiator.ID.String(), machine.ID)
				decision := application.EvaluateOfficialCandidate(policy, application.OfficialCandidate{Manifest: manifest, Content: material.Content})
				if decision.Decision != application.AISourceApprovedLocal {
					state.BlockerCode = blockerFromSourceDecision(decision)
					continue
				}
				foundAllowed = true
				candidateHit := knowledge.SearchHit{SourceID: manifest.SourceID, SourceRevision: manifest.Revision, ContentHash: manifest.ContentSHA256, Title: manifest.Title, Section: material.Path, Excerpt: boundedExcerpt(string(material.Content)), KnowledgeLayer: manifest.KnowledgeLayer, ApplicableBrands: manifest.ApplicableBrands, ApplicableModels: manifest.ApplicableModels, ApplicableFirmwareFamilies: manifest.ApplicableFirmwareFamilies}
				if application.ApplyDirectEvidenceGate(state.Question, []knowledge.SearchHit{candidateHit}).Decision != "supported" {
					state.BlockerCode = "no_direct_evidence"
					continue
				}
				if err := persistCandidateMaterial(options.RawRoot, runID, manifest, material.Path, material.Content); err != nil {
					state.BlockerCode = "ingestion_failed"
					continue
				}
				registerCommand := manifest.ToRegisterCommand(machine, material.MediaType, material.Content)
				registerCommand.IdempotencyKey = "r10-v4-register-" + manifest.ContentSHA256[:16]
				registeredSource, registerErr := service.RegisterSource(ctx, registerCommand)
				if registerErr != nil {
					state.BlockerCode = "ingestion_failed"
					continue
				}
				state.CandidateSourceIDs = appendUnique(state.CandidateSourceIDs, registeredSource.Source.SourceID)
				state.CandidateCount = len(state.CandidateSourceIDs)
				registered = append(registered, registeredCandidate{SourceID: registeredSource.Source.SourceID, RevisionID: registeredSource.Revision.ID, Created: registeredSource.Created})
				if len(registered) >= options.MaxNewRevisions {
					break
				}
			}
			if len(registered) >= options.MaxNewRevisions {
				break
			}
		}
		if !foundAllowed && state.BlockerCode == "" {
			state.BlockerCode = "rejected_policy"
		}
	}
	if err := waitForRegisteredRevisions(ctx, service, machine, registered, options.WaitSeconds, states); err != nil {
		return err
	}
	// Re-query after the bounded worker wait. Only evidence returned by the
	// actual Go retrieval path can become v4 gold; preflight text never binds a
	// chunk ID.
	finalBoundAt := time.Now().UTC()
	finalHits := make(map[string][]knowledge.SearchHit, len(base.Cases))
	for index := range base.Cases {
		if base.Cases[index].Category == "negative" {
			continue
		}
		state := stateForCase(states, base.Cases[index])
		hits, searchErr := searchCase(ctx, tools, initiator, &state, finalBoundAt)
		if searchErr != nil {
			setStateBlocker(states, base.Cases[index].CaseID, "blocked_dependency")
			continue
		}
		finalHits[base.Cases[index].CaseID] = hits
	}
	// Remove only cycle-created active revisions that failed the final direct
	// evidence gate. Pending/failed revisions are not promoted and remain
	// outside the active snapshot; their state is retained for audit.
	temporary, _, err := buildV4Dataset(base, "temporary", finalBoundAt, machine.ID, finalHits, blockersByState(states))
	if err != nil {
		return err
	}
	selectedSources := expectedSourceSet(temporary)
	if err := revokeUnselected(ctx, service, machine, registered, selectedSources); err != nil {
		return err
	}
	finalBoundAt = time.Now().UTC()
	for index := range base.Cases {
		if base.Cases[index].Category == "negative" {
			continue
		}
		state := stateForCase(states, base.Cases[index])
		hits, searchErr := searchCase(ctx, tools, initiator, &state, finalBoundAt)
		if searchErr != nil {
			setStateBlocker(states, base.Cases[index].CaseID, "blocked_dependency")
			continue
		}
		finalHits[base.Cases[index].CaseID] = hits
	}
	snapshot, err := readCoverageSnapshot(ctx, store, finalBoundAt)
	if err != nil {
		return err
	}
	result, records, err := buildV4Dataset(base, snapshot, finalBoundAt, machine.ID, finalHits, blockersByState(states))
	if err != nil {
		return err
	}
	if err := writeJSON(options.DatasetOutput, result); err != nil {
		return fmt.Errorf("write R10 v4 dataset: %w", err)
	}
	artifact := coverageReviewArtifact{SchemaVersion: "r10.coverage-ops-review.v1", Reviewer: application.LocalAIReviewerID, RuleVersion: application.DirectEvidenceGateVersion, RunID: runID, InitiatedBy: initiator.ID.String(), GeneratedAt: finalBoundAt, InputDataset: options.BaseDataset, SourceSnapshot: snapshot, ExternalProcessing: false, Cases: records}
	if err := writeJSON(filepath.Join(reportDir, "ai-review.json"), artifact); err != nil {
		return err
	}
	for index := range states {
		item := &states[index]
		item.CandidateSourceIDs = appendUnique(item.CandidateSourceIDs, expectedSourceIDs(result, item.CaseID)...)
		item.CandidateSourceIDs = uniqueStrings(item.CandidateSourceIDs)
		item.CandidateCount = len(item.CandidateSourceIDs)
		if caseValue, ok := findCase(result, item.CaseID); ok && caseValue.Decision == "supported" {
			item.Status = "supported"
			item.BlockerCode = ""
		} else if item.BlockerCode == "" {
			item.Status = "coverage_gap"
			item.BlockerCode = "no_direct_evidence"
		}
	}
	queue := buildCoverageQueue(finalBoundAt, snapshot, states)
	if err := writeJSON(filepath.Join(reportDir, "coverage-queue.json"), queue); err != nil {
		return err
	}
	if err := writeJSON(filepath.Join(reportDir, "cycle-summary.json"), cycleSummary{RunID: runID, InitiatedBy: initiator.ID.String(), RuleVersion: application.CoverageOpsPolicyVersion, DatasetVersion: result.DatasetVersion, SourceSnapshot: snapshot, HighRiskTargetCount: queue.TargetCount, SupportedCount: countQueueStatus(queue, "supported"), BlockedCount: countQueueStatus(queue, "coverage_gap"), RegisteredRevisionCount: len(registered)}); err != nil {
		return err
	}
	if err := runFinalEvaluation(ctx, options, cfg.DatabaseURL, reportDir); err != nil {
		return err
	}
	fmt.Printf("R10 v4 coverage cycle completed: dataset=%s report=%s supported=%d blocked=%d\n", options.DatasetOutput, reportDir, countQueueStatus(queue, "supported"), countQueueStatus(queue, "coverage_gap"))
	return nil
}

type cycleSummary struct {
	RunID                   string `json:"run_id"`
	InitiatedBy             string `json:"initiated_by"`
	RuleVersion             string `json:"rule_version"`
	DatasetVersion          string `json:"dataset_version"`
	SourceSnapshot          string `json:"source_snapshot"`
	HighRiskTargetCount     int    `json:"high_risk_target_count"`
	SupportedCount          int    `json:"supported_count"`
	BlockedCount            int    `json:"blocked_count"`
	RegisteredRevisionCount int    `json:"registered_revision_count"`
}

func buildKnowledgeCycleDependencies(ctx context.Context, cfg config.Config, store *postgres.Store) (*application.KnowledgeService, *application.KnowledgeTools, *riveradapter.Client, error) {
	objectStore, err := minio.New(cfg.MinIOEndpoint, cfg.MinIOAccessKey, cfg.MinIOSecretKey, cfg.MinIOBucket, cfg.MinIOUseSSL)
	if err != nil {
		return nil, nil, nil, err
	}
	queue, err := riveradapter.New(riveradapter.Options{Pool: store.Pool, Handler: application.UnavailableKnowledgeRevisionHandler{}, MaxWorkers: cfg.RiverMaxWorkers, JobTimeout: cfg.WorkerJobTimeout, MaxAttempts: cfg.WorkerMaxAttempts})
	if err != nil {
		return nil, nil, nil, err
	}
	knowledgeStore := store.WithKnowledgeTaskInserter(queue)
	var embedder application.QueryEmbedder
	if strings.TrimSpace(cfg.AIServiceURL) != "" && strings.TrimSpace(cfg.InternalSharedSecret) != "" {
		embedder, err = ai.NewQueryEmbedder(ai.QueryEmbedderOptions{BaseURL: cfg.AIServiceURL, SharedSecret: cfg.InternalSharedSecret, Timeout: 15 * time.Second})
		if err != nil {
			queue.Stop(context.Background())
			return nil, nil, nil, err
		}
	}
	service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: knowledgeStore, Objects: objectStore, Clock: platform.RealClock{}, IDs: platform.RandomIDs{}, QueryEmbedder: embedder})
	if err != nil {
		queue.Stop(context.Background())
		return nil, nil, nil, err
	}
	tools, err := application.NewKnowledgeTools(store, service, store, platform.RealClock{}, platform.RandomIDs{})
	if err != nil {
		queue.Stop(context.Background())
		return nil, nil, nil, err
	}
	return service, tools, queue, nil
}

func searchCase(ctx context.Context, tools *application.KnowledgeTools, actor identity.User, state *coverageCaseState, cutoff time.Time) ([]knowledge.SearchHit, error) {
	if cutoff.IsZero() {
		return tools.SearchKnowledgeWithFirmwareDirect(ctx, actor, state.Question, state.Brand, state.Model, state.FirmwareFamily, "", "", "", 10)
	}
	return tools.SearchKnowledgeWithFirmwareAtDirect(ctx, actor, state.Question, state.Brand, state.Model, state.FirmwareFamily, "", "", "", 10, cutoff)
}

func waitForRegisteredRevisions(ctx context.Context, service *application.KnowledgeService, actor identity.User, revisions []registeredCandidate, waitSeconds int, states []coverageCaseState) error {
	deadline := time.Now().Add(time.Duration(waitSeconds) * time.Second)
	for _, candidate := range revisions {
		if !candidate.Created {
			continue
		}
		for {
			current, err := service.GetRevisionAdmin(ctx, actor, candidate.RevisionID)
			if err != nil {
				return fmt.Errorf("read registered revision %s: %w", candidate.RevisionID, err)
			}
			switch current.Revision.Status {
			case knowledge.RevisionActive:
				goto next
			case knowledge.RevisionFailed, knowledge.RevisionRevoked:
				markRegisteredState(states, candidate.SourceID, "ingestion_failed")
				goto next
			}
			if waitSeconds == 0 || time.Now().After(deadline) {
				markRegisteredState(states, candidate.SourceID, "blocked_dependency")
				goto next
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
	next:
	}
	return nil
}

func revokeUnselected(ctx context.Context, service *application.KnowledgeService, actor identity.User, registered []registeredCandidate, selected map[string]struct{}) error {
	for _, candidate := range registered {
		if !candidate.Created {
			continue
		}
		if _, ok := selected[candidate.SourceID]; ok {
			continue
		}
		current, err := service.GetRevisionAdmin(ctx, actor, candidate.RevisionID)
		if err != nil {
			return err
		}
		if current.Revision.Status != knowledge.RevisionActive && current.Revision.Status != knowledge.RevisionNeedsReview {
			continue
		}
		if _, err := service.RevokeRevisionIdempotent(ctx, actor, candidate.RevisionID, "r10-v4-revoke-"+candidate.RevisionID.String()); err != nil {
			return fmt.Errorf("revoke unselected revision %s: %w", candidate.RevisionID, err)
		}
	}
	return nil
}

func readCoverageSnapshot(ctx context.Context, store *postgres.Store, cutoff time.Time) (string, error) {
	rows, err := store.Pool.Query(ctx, `
		SELECT src.source_id, r.id::text, r.content_sha256, r.status::text, r.parser_version,
		       COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(src.knowledge_layer, ''), 'exact_model'),
		       src.applicable_firmware_families::text, src.applicable_firmware_versions::text,
		       r.applicable_firmware_families::text, r.applicable_firmware_versions::text
		FROM document_revisions r
		JOIN knowledge_documents d ON d.id = r.document_id
		JOIN knowledge_sources src ON src.id = d.source_id
		WHERE r.status = 'active' AND r.updated_at <= $1
		ORDER BY src.source_id, r.id`, cutoff)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	hasher := sha256.New()
	for rows.Next() {
		var sourceID, revisionID, contentSHA256, status, parserVersion, layer string
		var sourceFamilies, sourceVersions, revisionFamilies, revisionVersions string
		if err := rows.Scan(&sourceID, &revisionID, &contentSHA256, &status, &parserVersion, &layer, &sourceFamilies, &sourceVersions, &revisionFamilies, &revisionVersions); err != nil {
			return "", err
		}
		_, _ = fmt.Fprintf(hasher, "%s|%s|%s|%s|%s|%s|%s|%s|%s|%s\n", sourceID, revisionID, contentSHA256, status, parserVersion, layer, sourceFamilies, sourceVersions, revisionFamilies, revisionVersions)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func runFinalEvaluation(ctx context.Context, options cycleOptions, databaseURL, reportDir string) error {
	codeVersion := strings.TrimSpace(os.Getenv("EVAL_CODE_VERSION"))
	if codeVersion == "" {
		codeVersion = "r10-v4-cycle-local"
	}
	command := exec.CommandContext(ctx, "go", "run", "./cmd/eval-multibrand", "--run", "--dataset", options.DatasetOutput, "--output-dir", reportDir, "--performance-iterations", strconv.Itoa(options.Performance))
	command.Env = append(os.Environ(), "EVAL_CODE_VERSION="+codeVersion, "EVAL_DATABASE_URL="+databaseURL)
	command.Dir, _ = os.Getwd()
	output, err := command.CombinedOutput()
	if len(output) > 4000 {
		output = output[len(output)-4000:]
	}
	if len(output) > 0 {
		fmt.Print(string(output))
	}
	if err != nil {
		return fmt.Errorf("R10 v4 final evaluation failed: %w", err)
	}
	return nil
}

func validateBaseDataset(value coverageDataset) error {
	if value.DatasetVersion != "r10-open-firmware-v3-ai-reviewed" || value.Status != "bound" || value.ReviewStatus != "ai_reviewed" || value.Reviewer != application.LocalAIReviewerID || len(value.Cases) != 60 {
		return errors.New("R10 v4 cycle requires the frozen r10-open-firmware-v3-ai-reviewed dataset with 60 cases")
	}
	negative := 0
	positive := 0
	for _, item := range value.Cases {
		if strings.TrimSpace(item.CaseID) == "" || strings.TrimSpace(item.Question) == "" {
			return errors.New("R10 v4 base dataset contains an incomplete case")
		}
		if item.Category == "negative" {
			negative++
			continue
		}
		positive++
	}
	if positive != 50 || negative != 10 {
		return fmt.Errorf("R10 v4 base dataset requires 50 positives and 10 negatives: positives=%d negatives=%d", positive, negative)
	}
	return nil
}

func statesFromBase(value coverageDataset, hits map[string][]knowledge.SearchHit) []coverageCaseState {
	result := make([]coverageCaseState, 0, len(application.HighRiskCoverageCaseIDs))
	for _, item := range value.Cases {
		if !application.IsHighRiskCoverageCase(item.CaseID) {
			continue
		}
		state := coverageStateForCase(item)
		state.CandidateSourceIDs = uniqueStrings(hitsSourceIDs(hits[item.CaseID]))
		state.CandidateCount = len(state.CandidateSourceIDs)
		result = append(result, state)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].CaseID < result[j].CaseID })
	return result
}

func coverageStateForCase(item coverageCase) coverageCaseState {
	return coverageCaseState{
		CaseID:         item.CaseID,
		Brand:          item.Brand,
		Model:          item.Model,
		FirmwareFamily: item.FirmwareFamily,
		RiskLevel:      item.RiskLevel,
		EvidenceType:   evidenceType(item.Question),
		Question:       item.Question,
	}
}

func matchingEntries(entries []application.OfficialUpstream, state coverageCaseState) []application.OfficialUpstream {
	result := make([]application.OfficialUpstream, 0)
	for _, entry := range entries {
		if !containsFold(entry.ApplicableBrands, state.Brand) || !containsFold(entry.ApplicableModels, state.Model) || !containsFold(entry.ApplicableFirmwareFamilies, state.FirmwareFamily) {
			continue
		}
		result = append(result, entry)
	}
	return result
}

func hitsSourceIDs(hits []knowledge.SearchHit) []string {
	result := make([]string, 0, len(hits))
	for _, hit := range hits {
		if strings.TrimSpace(hit.SourceID) != "" {
			result = append(result, hit.SourceID)
		}
	}
	return result
}

func expectedSourceSet(value coverageDataset) map[string]struct{} {
	result := map[string]struct{}{}
	for _, item := range value.Cases {
		for _, sourceID := range item.ExpectedSourceIDs {
			result[sourceID] = struct{}{}
		}
	}
	return result
}

func expectedSourceIDs(value coverageDataset, caseID string) []string {
	item, ok := findCase(value, caseID)
	if !ok {
		return nil
	}
	return append([]string(nil), item.ExpectedSourceIDs...)
}

func findCase(value coverageDataset, caseID string) (coverageCase, bool) {
	for _, item := range value.Cases {
		if item.CaseID == caseID {
			return item, true
		}
	}
	return coverageCase{}, false
}

func stateByCase(states []coverageCaseState, caseID string) coverageCaseState {
	for _, item := range states {
		if item.CaseID == caseID {
			return item
		}
	}
	return coverageCaseState{CaseID: caseID}
}

func stateForCase(states []coverageCaseState, item coverageCase) coverageCaseState {
	state := stateByCase(states, item.CaseID)
	if state.Question != "" {
		return state
	}
	return coverageStateForCase(item)
}

func setStateBlocker(states []coverageCaseState, caseID, blocker string) {
	for index := range states {
		if states[index].CaseID == caseID {
			states[index].BlockerCode = blocker
			states[index].Status = "coverage_gap"
			return
		}
	}
}

func markRegisteredState(states []coverageCaseState, sourceID, blocker string) {
	for index := range states {
		if containsFold(states[index].CandidateSourceIDs, sourceID) {
			states[index].BlockerCode = blocker
			states[index].Status = "coverage_gap"
		}
	}
}

func blockersByState(states []coverageCaseState) map[string]string {
	result := make(map[string]string, len(states))
	for _, item := range states {
		if item.BlockerCode != "" {
			result[item.CaseID] = item.BlockerCode
		}
	}
	return result
}

func blockerFromSourceDecision(decision application.CoverageSourceDecision) string {
	if decision.Decision == application.AISourceHumanRequired || decision.BlockerCode == "external_processing_requires_human" {
		return "awaiting_human_license"
	}
	return "rejected_policy"
}

func countQueueStatus(queue application.CoverageQueue, status string) int {
	count := 0
	for _, item := range queue.Items {
		if item.Status == status {
			count++
		}
	}
	return count
}

func caseInputHash(item *coverageCase, hits []knowledge.SearchHit) string {
	value := item.CaseID + "|" + item.Question
	for _, hit := range hits {
		value += "|" + hit.ChunkID.String() + "|" + hit.SourceID + "|" + hit.SourceRevision + "|" + hit.ContentHash
	}
	return sha256Hex([]byte(value))
}

func evidenceType(question string) string {
	value := strings.ToLower(question)
	switch {
	case strings.Contains(value, "安全") || strings.Contains(value, "风险") || strings.Contains(value, "热保护") || strings.Contains(value, "带电") || strings.Contains(value, "停止") || strings.Contains(value, "power off"):
		return "safety_boundary"
	case strings.Contains(value, "版本") || strings.Contains(value, "兼容") || strings.Contains(value, "revision") || strings.Contains(value, "firmware"):
		return "version_compatibility"
	case strings.Contains(value, "配置") || strings.Contains(value, "字段") || strings.Contains(value, "eeprom") || strings.Contains(value, "printer.cfg") || strings.Contains(value, "pin"):
		return "configuration_field"
	case strings.Contains(value, "如何") || strings.Contains(value, "步骤") || strings.Contains(value, "检查") || strings.Contains(value, "处理") || strings.Contains(value, "设置") || strings.Contains(value, "how"):
		return "operation_steps"
	default:
		return "fault_cause"
	}
}

func boundedExcerpt(value string) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= 1000 {
		return string(runes)
	}
	return string(runes[:1000])
}

func readJSON[T any](filePath string) (T, error) {
	var value T
	body, err := os.ReadFile(filePath)
	if err != nil {
		return value, err
	}
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return value, err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return value, errors.New("JSON contains trailing data")
	}
	return value, nil
}

func writeJSON(filePath string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(filePath), 0o750); err != nil {
		return err
	}
	return os.WriteFile(filePath, data, 0o640)
}

func persistCandidateMaterial(root, runID string, manifest application.SourceManifest, sourcePath string, content []byte) error {
	root = strings.TrimSpace(root)
	if root == "" || strings.TrimSpace(runID) == "" || strings.TrimSpace(manifest.SourceID) == "" || len(content) == 0 {
		return errors.New("candidate material archive requires a local root, run, source and content")
	}
	directory := filepath.Join(root, safeArtifactName(runID), safeArtifactName(manifest.SourceID))
	if err := os.MkdirAll(directory, 0o750); err != nil {
		return fmt.Errorf("create candidate archive: %w", err)
	}
	if err := writeJSON(filepath.Join(directory, "manifest.json"), manifest); err != nil {
		return fmt.Errorf("write candidate manifest: %w", err)
	}
	contentName := safeArtifactName(sourcePath)
	if contentName == "" {
		contentName = "source.txt"
	}
	contentName += ".content"
	if err := os.WriteFile(filepath.Join(directory, contentName), content, 0o640); err != nil {
		return fmt.Errorf("write candidate content: %w", err)
	}
	return nil
}

func safeArtifactName(value string) string {
	value = strings.TrimSpace(value)
	var builder strings.Builder
	for _, char := range value {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || char == '-' || char == '_' || char == '.' {
			builder.WriteRune(char)
		} else {
			builder.WriteByte('_')
		}
	}
	result := strings.Trim(builder.String(), "._")
	if result == "." || result == ".." {
		return ""
	}
	if len(result) > 180 {
		return result[:180]
	}
	return result
}

func sha256Hex(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func appendUnique(values []string, additions ...string) []string {
	result := append([]string(nil), values...)
	for _, value := range additions {
		if strings.TrimSpace(value) == "" || containsFold(result, value) {
			continue
		}
		result = append(result, value)
	}
	return result
}

func uniqueStrings(values []string) []string {
	result := make([]string, 0, len(values))
	seen := map[string]struct{}{}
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
	sort.Strings(result)
	return result
}

func containsFold(values []string, wanted string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(wanted)) {
			return true
		}
	}
	return false
}

func nonEmptyOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
