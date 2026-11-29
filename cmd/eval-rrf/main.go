package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/memory"
	"github.com/zhoujianlin/DeviceCopilot/internal/adapters/postgres"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
	"github.com/zhoujianlin/DeviceCopilot/internal/platform"
)

const rrfFirmwareFamily = knowledge.FirmwareRepRapFirmware

type candidate struct {
	Manifest   string
	RawFile    string
	Historical bool
}

type report struct {
	SchemaVersion string            `json:"schema_version"`
	Dataset       string            `json:"dataset"`
	CodeVersion   string            `json:"code_version"`
	Status        string            `json:"status"`
	CheckedAt     time.Time         `json:"checked_at"`
	Candidates    []candidateReport `json:"candidates"`
	Isolation     isolationReport   `json:"isolation"`
	Checks        checkReport       `json:"checks"`
}

type candidateReport struct {
	SourceID              string   `json:"source_id"`
	Revision              string   `json:"revision"`
	HistoricalQuarantine  bool     `json:"historical_quarantine,omitempty"`
	ManifestPath          string   `json:"manifest_path"`
	RawFilePath           string   `json:"raw_file_path"`
	TermsURL              string   `json:"terms_url,omitempty"`
	License               string   `json:"license,omitempty"`
	AllowedUse            string   `json:"allowed_use,omitempty"`
	ContentHash           string   `json:"content_hash,omitempty"`
	FileMediaType         string   `json:"file_media_type,omitempty"`
	Reviewer              string   `json:"reviewer,omitempty"`
	ReviewedAt            string   `json:"reviewed_at,omitempty"`
	ManifestValid         bool     `json:"manifest_valid"`
	SnapshotHashMatches   bool     `json:"snapshot_hash_matches"`
	ReviewStatus          string   `json:"review_status"`
	ReviewMethod          string   `json:"review_method,omitempty"`
	Disposition           string   `json:"disposition,omitempty"`
	AllowExternalProcess  bool     `json:"allow_external_processing"`
	ActiveRevision        bool     `json:"active_revision"`
	ScopePassed           bool     `json:"firmware_ecosystem_scope_passed"`
	NonEmptyChunks        int      `json:"non_empty_chunks"`
	ChunkCount            int      `json:"chunk_count"`
	Embedding1024Count    int      `json:"embedding_1024_count"`
	CitationTotal         int      `json:"citation_total"`
	CitationAccessible    int      `json:"citation_accessible"`
	CitationAccessibility float64  `json:"citation_accessibility"`
	Status                string   `json:"status"`
	FailureReasons        []string `json:"failure_reasons,omitempty"`
}

type checkReport struct {
	AllSnapshotsValid        bool `json:"all_snapshots_valid"`
	AllActiveApproved        bool `json:"all_active_approved"`
	AllScopesPassed          bool `json:"all_firmware_ecosystem_scopes_passed"`
	AllBodiesNonEmpty        bool `json:"all_bodies_non_empty"`
	AllEmbeddings1024        bool `json:"all_embeddings_1024"`
	CitationAccessibility100 bool `json:"citation_accessibility_100_percent"`
	IsolationPassed          bool `json:"isolation_passed"`
	RejectedQuarantinePassed bool `json:"rejected_quarantine_passed"`
}

type isolationReport struct {
	Query             string   `json:"query"`
	MatchedSourceIDs  []string `json:"matched_source_ids"`
	InvalidLayers     int      `json:"invalid_layers"`
	BrandBoundHits    int      `json:"brand_bound_hits"`
	ModelBoundHits    int      `json:"model_bound_hits"`
	ForeignFamilyHits int      `json:"foreign_family_hits"`
	Passed            bool     `json:"passed"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	root := flag.String("root", ".", "workspace root")
	output := flag.String("output", "", "independent RRF report path")
	requireActive := flag.Bool("require-active", false, "fail unless every reviewed candidate is active")
	flag.Parse()
	codeVersion := strings.TrimSpace(os.Getenv("EVAL_CODE_VERSION"))
	if codeVersion == "" {
		codeVersion = "local-uncommitted"
	}
	rootPath, err := filepath.Abs(*root)
	if err != nil {
		return err
	}
	candidates := []candidate{
		{Manifest: "data/source-registry/reprapfirmware-machine-config-readme-reviewed-2026-08-08.json", RawFile: "raw-materials/rrf/duet3d/machine-config-readme/commit-bef2faf7dc7dc66444d608027130ce79f39ec09c/README.md"},
		{Manifest: "data/source-registry/reprapfirmware-overview-approved-local-2026-08-09.json", RawFile: "raw-materials/rrf/duet3d/overview/retrieved-2026-08-08/snapshot.html"},
		{Manifest: "data/source-registry/reprapfirmware-machine-config-web-approved-local-2026-08-09.json", RawFile: "raw-materials/rrf/duet3d/machine-config-web/retrieved-2026-08-08/snapshot.html"},
		// Keep the prior AI quarantine records in the independent report so the
		// active approval and historical non-leakage checks stay separate.
		{Manifest: "data/source-registry/reprapfirmware-overview-candidate-2026-08-08.json", RawFile: "raw-materials/rrf/duet3d/overview/retrieved-2026-08-08/snapshot.html", Historical: true},
		{Manifest: "data/source-registry/reprapfirmware-machine-config-web-candidate-2026-08-08.json", RawFile: "raw-materials/rrf/duet3d/machine-config-web/retrieved-2026-08-08/snapshot.html", Historical: true},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	databaseURL := strings.TrimSpace(os.Getenv("EVAL_DATABASE_URL"))
	if databaseURL == "" {
		databaseURL = strings.TrimSpace(os.Getenv("DATABASE_URL"))
	}
	value := report{SchemaVersion: "rrf.independent-eval.v1", Dataset: "rrf-approved-local-2026-08-09", CodeVersion: codeVersion, Status: "passed", CheckedAt: time.Now().UTC(), Candidates: make([]candidateReport, 0, len(candidates))}
	for _, item := range candidates {
		candidateValue, manifest, err := inspectSnapshot(rootPath, item)
		if err != nil {
			return err
		}
		value.Candidates = append(value.Candidates, candidateValue)
		_ = manifest
	}
	if databaseURL == "" {
		value.Status = "pending"
		for index := range value.Candidates {
			if value.Candidates[index].Disposition == "rejected_quarantine" || value.Candidates[index].ReviewStatus == "rejected" {
				continue
			}
			value.Candidates[index].Status = "pending"
			value.Candidates[index].FailureReasons = append(value.Candidates[index].FailureReasons, "database_not_configured")
		}
		value.Checks = aggregateChecks(value.Candidates, value.Isolation)
	} else {
		store, err := postgres.New(ctx, databaseURL, 2, 0)
		if err != nil {
			return fmt.Errorf("connect RRF evaluation database: %w", err)
		}
		defer store.Close()
		actor, err := findActor(ctx, store)
		if err != nil {
			return err
		}
		service, err := application.NewKnowledgeService(application.KnowledgeServiceOptions{Store: store, Objects: memory.NewObjectStore(), Clock: platform.RealClock{}, IDs: platform.RandomIDs{}})
		if err != nil {
			return err
		}
		for index, item := range candidates {
			manifestData, err := os.ReadFile(filepath.Join(rootPath, item.Manifest))
			if err != nil {
				return fmt.Errorf("read RRF manifest for active evaluation %s: %w", item.Manifest, err)
			}
			manifest, err := application.ParseSourceManifest(manifestData)
			if err != nil {
				return fmt.Errorf("parse RRF manifest for active evaluation %s: %w", item.Manifest, err)
			}
			if err := evaluateActive(ctx, store, service, actor, rootPath, item, manifest, &value.Candidates[index]); err != nil {
				return err
			}
		}
		value.Isolation = evaluateIsolation(ctx, store, actor)
		value.Checks = aggregateChecks(value.Candidates, value.Isolation)
		if !value.Checks.AllActiveApproved || !value.Checks.AllScopesPassed || !value.Checks.AllBodiesNonEmpty || !value.Checks.AllEmbeddings1024 || !value.Checks.CitationAccessibility100 || !value.Checks.IsolationPassed || !value.Checks.RejectedQuarantinePassed {
			value.Status = "pending"
			for _, item := range value.Candidates {
				if item.Status == "failed" {
					value.Status = "failed"
					break
				}
			}
		}
	}
	if *output == "" {
		*output = filepath.Join("eval", "reports", "generated", "rrf", value.CheckedAt.Format("20060102T150405Z"), "report.json")
	}
	if err := writeReport(*output, value); err != nil {
		return err
	}
	fmt.Printf("RRF independent evaluation %s: %s\n", value.Status, *output)
	if *requireActive && value.Status != "passed" {
		return fmt.Errorf("RRF candidates are not independently active and isolated; report=%s", *output)
	}
	return nil
}

func inspectSnapshot(root string, item candidate) (candidateReport, application.SourceManifest, error) {
	value := candidateReport{ManifestPath: item.Manifest, RawFilePath: item.RawFile, HistoricalQuarantine: item.Historical, Status: "failed"}
	manifestData, err := os.ReadFile(filepath.Join(root, item.Manifest))
	if err != nil {
		return value, application.SourceManifest{}, fmt.Errorf("read RRF manifest %s: %w", item.Manifest, err)
	}
	manifest, err := application.ParseSourceManifest(manifestData)
	if err != nil {
		value.FailureReasons = append(value.FailureReasons, "manifest_invalid")
		return value, application.SourceManifest{}, nil
	}
	value.ManifestValid = true
	value.SourceID = manifest.SourceID
	value.Revision = manifest.Revision
	value.TermsURL = manifest.TermsURL
	value.License = manifest.License
	value.AllowedUse = manifest.AllowedUse
	value.ContentHash = strings.ToLower(manifest.ContentSHA256)
	value.FileMediaType = manifest.FileMediaType
	value.ReviewStatus = string(manifest.ReviewStatus)
	value.ReviewMethod = reviewMethod(manifest.Notes)
	value.AllowExternalProcess = manifest.AllowExternalProcessing
	if manifest.ReviewerID != nil {
		value.Reviewer = manifest.ReviewerID.String()
	}
	if manifest.ReviewedAt != nil {
		value.ReviewedAt = manifest.ReviewedAt.UTC().Format(time.RFC3339)
	}
	raw, err := os.ReadFile(filepath.Join(root, item.RawFile))
	if err != nil {
		value.FailureReasons = append(value.FailureReasons, "snapshot_missing")
		return value, manifest, nil
	}
	value.SnapshotHashMatches = sha256Hex(raw) == strings.ToLower(manifest.ContentSHA256)
	if !value.SnapshotHashMatches {
		value.FailureReasons = append(value.FailureReasons, "snapshot_hash_mismatch")
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		value.FailureReasons = append(value.FailureReasons, "snapshot_empty")
	}
	if manifest.ReviewStatus == knowledge.ReviewRejected {
		value.Disposition = "rejected_quarantine"
		value.Status = "rejected_quarantined"
		value.FailureReasons = append(value.FailureReasons, "auto_rejected_quarantine_not_indexed")
	}
	return value, manifest, nil
}

func evaluateActive(ctx context.Context, store *postgres.Store, service *application.KnowledgeService, actor identity.User, root string, item candidate, manifest application.SourceManifest, value *candidateReport) error {
	if manifest.ReviewStatus == knowledge.ReviewRejected {
		return evaluateRejected(ctx, store, manifest, value)
	}
	var revisionID uuid.UUID
	var revisionStatus, sourceReview string
	var allowExternal bool
	if err := store.Pool.QueryRow(ctx, `SELECT r.id, r.status::text, src.review_status::text, src.allow_external_processing FROM document_revisions r JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources src ON src.id = d.source_id WHERE src.source_id = $1 AND src.revision = $2`, value.SourceID, manifest.Revision).Scan(&revisionID, &revisionStatus, &sourceReview, &allowExternal); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			value.Status = "pending"
			value.FailureReasons = append(value.FailureReasons, "no_registered_revision")
			return nil
		}
		return err
	}
	value.ActiveRevision = revisionStatus == "active"
	value.ReviewStatus = sourceReview
	value.AllowExternalProcess = allowExternal
	if revisionStatus != "active" || sourceReview != "approved" {
		value.Status = "pending"
		value.FailureReasons = append(value.FailureReasons, "revision_or_review_not_active")
		return nil
	}
	if allowExternal {
		value.FailureReasons = append(value.FailureReasons, "external_processing_not_disabled")
	}
	var layer string
	var brands, models, families []byte
	if err := store.Pool.QueryRow(ctx, `SELECT COALESCE(NULLIF(r.knowledge_layer, ''), NULLIF(src.knowledge_layer, ''), 'exact_model'), src.applicable_brands, src.applicable_models, src.applicable_firmware_families FROM document_revisions r JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources src ON src.id = d.source_id WHERE r.id = $1`, revisionID).Scan(&layer, &brands, &models, &families); err != nil {
		return err
	}
	brandValues := jsonStringArray(brands)
	modelValues := jsonStringArray(models)
	familyValues := jsonStringArray(families)
	value.ScopePassed = layer == string(knowledge.LayerFirmwareEcosystem) && len(brandValues) == 0 && len(modelValues) == 0 && contains(familyValues, rrfFirmwareFamily) && !allowExternal
	if !value.ScopePassed {
		value.FailureReasons = append(value.FailureReasons, "scope_not_ecosystem_only")
	}
	rows, err := store.Pool.Query(ctx, `SELECT d.id, c.section, c.content, c.page, src.canonical_url, e.dimensions, e.is_active FROM document_revisions r JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources src ON src.id = d.source_id JOIN document_chunks c ON c.revision_id = r.id LEFT JOIN document_embeddings e ON e.chunk_id = c.id WHERE r.id = $1 ORDER BY c.chunk_index, c.id`, revisionID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var documentID uuid.UUID
		var section, content, sourceURL string
		var page *int
		var dimensions *int
		var active *bool
		if err := rows.Scan(&documentID, &section, &content, &page, &sourceURL, &dimensions, &active); err != nil {
			return err
		}
		value.ChunkCount++
		if strings.TrimSpace(content) != "" {
			value.NonEmptyChunks++
		}
		if dimensions != nil && active != nil && *active && *dimensions == 1024 {
			value.Embedding1024Count++
		}
		value.CitationTotal++
		if err := service.ValidateCitation(ctx, actor, application.KnowledgeCitation{DocumentID: documentID, RevisionID: revisionID, Section: section, Excerpt: content, SourceURL: sourceURL}); err == nil {
			value.CitationAccessible++
		}
		_ = page
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if value.CitationTotal > 0 {
		value.CitationAccessibility = float64(value.CitationAccessible) / float64(value.CitationTotal)
	}
	value.Status = "passed"
	if !value.ScopePassed || value.ChunkCount == 0 || value.NonEmptyChunks != value.ChunkCount || value.Embedding1024Count != value.ChunkCount || value.CitationAccessible != value.CitationTotal {
		value.Status = "failed"
	}
	return nil
}

func evaluateRejected(ctx context.Context, store *postgres.Store, manifest application.SourceManifest, value *candidateReport) error {
	var activeCount int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM document_revisions r JOIN knowledge_documents d ON d.id = r.document_id JOIN knowledge_sources src ON src.id = d.source_id WHERE src.source_id = $1 AND src.revision = $2 AND r.status = 'active'`, manifest.SourceID, manifest.Revision).Scan(&activeCount); err != nil {
		return err
	}
	value.Disposition = "rejected_quarantine"
	value.Status = "rejected_quarantined"
	if activeCount > 0 {
		value.Status = "failed"
		value.FailureReasons = append(value.FailureReasons, "rejected_candidate_is_active")
	}
	return nil
}

func evaluateIsolation(ctx context.Context, store *postgres.Store, actor identity.User) isolationReport {
	value := isolationReport{Query: "RRF firmware ecosystem reference", Passed: true}
	hits, err := store.SearchKnowledge(ctx, actor, knowledge.SearchQuery{Text: "RepRapFirmware configuration", FirmwareFamily: rrfFirmwareFamily, KnowledgeLayer: knowledge.LayerFirmwareEcosystem, Limit: 10})
	if err != nil {
		value.Passed = false
		return value
	}
	seen := map[string]struct{}{}
	for _, hit := range hits {
		if _, ok := seen[hit.SourceID]; !ok {
			seen[hit.SourceID] = struct{}{}
			value.MatchedSourceIDs = append(value.MatchedSourceIDs, hit.SourceID)
		}
		if hit.KnowledgeLayer != knowledge.LayerFirmwareEcosystem {
			value.InvalidLayers++
		}
		if len(hit.ApplicableBrands) > 0 {
			value.BrandBoundHits++
		}
		if len(hit.ApplicableModels) > 0 {
			value.ModelBoundHits++
		}
		if !contains(hit.ApplicableFirmwareFamilies, rrfFirmwareFamily) {
			value.ForeignFamilyHits++
		}
	}
	value.Passed = isolationChecksPass(value, len(hits))
	return value
}

func isolationChecksPass(value isolationReport, hitCount int) bool {
	return hitCount > 0 && value.InvalidLayers == 0 && value.BrandBoundHits == 0 && value.ModelBoundHits == 0 && value.ForeignFamilyHits == 0
}

func aggregateChecks(values []candidateReport, isolation isolationReport) checkReport {
	value := checkReport{AllSnapshotsValid: len(values) > 0, AllActiveApproved: len(values) > 0, AllScopesPassed: len(values) > 0, AllBodiesNonEmpty: len(values) > 0, AllEmbeddings1024: len(values) > 0, CitationAccessibility100: len(values) > 0, IsolationPassed: isolation.Passed, RejectedQuarantinePassed: true}
	for _, item := range values {
		value.AllSnapshotsValid = value.AllSnapshotsValid && item.ManifestValid && item.SnapshotHashMatches
		if item.ReviewStatus == "rejected" || item.Disposition == "rejected_quarantine" {
			value.RejectedQuarantinePassed = value.RejectedQuarantinePassed && item.Status == "rejected_quarantined" && !item.ActiveRevision && !item.AllowExternalProcess
			continue
		}
		value.AllActiveApproved = value.AllActiveApproved && item.ActiveRevision && item.ReviewStatus == "approved" && !item.AllowExternalProcess
		value.AllScopesPassed = value.AllScopesPassed && item.ScopePassed
		value.AllBodiesNonEmpty = value.AllBodiesNonEmpty && item.ChunkCount > 0 && item.NonEmptyChunks == item.ChunkCount
		value.AllEmbeddings1024 = value.AllEmbeddings1024 && item.ChunkCount > 0 && item.Embedding1024Count == item.ChunkCount
		value.CitationAccessibility100 = value.CitationAccessibility100 && item.CitationTotal > 0 && item.CitationAccessible == item.CitationTotal
	}
	return value
}

func reviewMethod(notes string) string {
	normalized := strings.ToLower(notes)
	if strings.Contains(normalized, "review_method=admin_license_confirmation") {
		return "admin_license_confirmation"
	}
	if strings.Contains(normalized, "review_method=ai_reviewer") {
		return "ai_reviewer"
	}
	return "human_or_manifest"
}

func findActor(ctx context.Context, store *postgres.Store) (identity.User, error) {
	var id uuid.UUID
	if err := store.Pool.QueryRow(ctx, `SELECT id FROM users WHERE role = 'admin' ORDER BY created_at, id LIMIT 1`).Scan(&id); err != nil {
		return identity.User{}, fmt.Errorf("find RRF evaluation admin: %w", err)
	}
	actor, err := store.FindUserByID(ctx, id)
	if err != nil || actor.Role != identity.RoleAdmin {
		return identity.User{}, errors.New("RRF evaluation actor must be an admin")
	}
	return actor, nil
}

func sha256Hex(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func contains(values []string, expected string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), expected) {
			return true
		}
	}
	return false
}

func jsonStringArray(value []byte) []string {
	var values []string
	if err := json.Unmarshal(value, &values); err != nil {
		return nil
	}
	return values
}

func writeReport(path string, value report) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o640)
}
