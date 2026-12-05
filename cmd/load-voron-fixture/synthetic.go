package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	capabilityadapter "github.com/2116657276/DevicePilot/internal/adapters/capability"
	"github.com/2116657276/DevicePilot/internal/adapters/postgres"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/2116657276/DevicePilot/internal/platform/config"
)

const (
	demoSourceID      = "devicepilot-demo-s1-configuration"
	demoBrand         = "DevicePilot Demo"
	demoModel         = "S1"
	demoParserVersion = "synthetic-text-v1"
)

func loadSyntheticDemo(cfg config.Config) (fixtureBundle, application.SourceManifest, application.RuntimeCapabilityRelease, error) {
	var bundle fixtureBundle
	var source application.SourceManifest
	var release application.RuntimeCapabilityRelease
	manifest, err := capabilityadapter.LoadManifest(cfg.CapabilityManifestPath)
	if err != nil {
		return bundle, source, release, err
	}
	if manifest.ManifestID != "synthetic-demo-v1" || len(manifest.Capabilities) != 1 || len(manifest.Capabilities[0].Evidence) != 1 {
		return bundle, source, release, errors.New("seed requires the synthetic demo capability release")
	}
	capability := manifest.Capabilities[0]
	evidence := capability.Evidence[0]
	if evidence.SourceID != demoSourceID || capability.Scope.Brand != demoBrand || capability.Scope.Model != demoModel {
		return bundle, source, release, errors.New("unexpected synthetic demo identity")
	}
	raw, err := os.ReadFile(filepath.Join(cfg.CapabilitySourceRegistryPath, "configuration.json"))
	if err != nil {
		return bundle, source, release, err
	}
	source, err = application.ParseSourceManifest(raw)
	if err != nil {
		return bundle, source, release, err
	}
	dataset, err := capabilityadapter.LoadR10Dataset(cfg.CapabilityDatasetPath)
	if err != nil {
		return bundle, source, release, err
	}
	registry, err := capabilityadapter.LoadSourceRegistryDir(cfg.CapabilitySourceRegistryPath)
	if err != nil {
		return bundle, source, release, err
	}
	if err := capabilityadapter.ValidateReleaseArtifacts(manifest, dataset, registry); err != nil {
		return bundle, source, release, err
	}
	releaseCases, err := capabilityadapter.LoadCapabilityReleaseDataset(cfg.CapabilityReleaseDatasetPath)
	if err != nil {
		return bundle, source, release, err
	}
	release, err = capabilityadapter.LoadRuntimeCapabilityRelease(cfg.CapabilityRuntimeReleasePath)
	if err != nil {
		return bundle, source, release, err
	}
	if _, err := application.ValidatePublishedCapabilityRelease(release, manifest, releaseCases); err != nil {
		return bundle, source, release, err
	}
	original, err := os.ReadFile(filepath.Join(filepath.Dir(cfg.CapabilityManifestPath), "configuration.txt"))
	if err != nil {
		return bundle, source, release, err
	}
	content := strings.TrimSpace(string(original))
	if source.SourceID != demoSourceID || source.ReviewerID == nil || source.ReviewStatus != knowledge.ReviewApproved ||
		source.Visibility != knowledge.VisibilityPublic || source.AllowExternalProcessing ||
		fmt.Sprintf("%x", sha256.Sum256(original)) != source.ContentSHA256 || fmt.Sprintf("%x", sha256.Sum256([]byte(content))) != evidence.ChunkSHA256 {
		return bundle, source, release, errors.New("synthetic source or chunk differs from the reviewed release")
	}
	chunkID, err := uuid.Parse(evidence.ChunkID)
	if err != nil {
		return bundle, source, release, err
	}
	revisionID := uuid.NewSHA1(uuid.NameSpaceURL, []byte(demoSourceID+"/"+source.Revision))
	bundle = fixtureBundle{
		SourceID: demoSourceID, Revision: source.Revision, Original: original,
		Parsed: knowledge.ParsedDocument{
			RevisionID: revisionID, ContentSHA256: source.ContentSHA256, ParserVersion: demoParserVersion,
			Quality: knowledge.QualityReport{Pages: 1, ModelMatched: true, LicenseRegistered: true},
			Chunks: []knowledge.Chunk{{
				ID: chunkID, RevisionID: revisionID, Title: source.Title, Section: "配置结构",
				Content: content, ContentHash: evidence.ChunkSHA256, Language: source.Language,
				ParserVersion: demoParserVersion, ApplicableModels: []string{demoModel},
			}},
		},
	}
	return bundle, source, release, bundle.Parsed.ValidateKeywordOnlyShape()
}

func seedDemoProduct(ctx context.Context, store *postgres.Store) error {
	_, err := store.Pool.Exec(ctx, `
		INSERT INTO product_models (id, category, brand, model, firmware_family, coverage_level, status, created_at)
		VALUES ($1, '3d_printer', $2, $3, 'klipper', 'limited', 'active', now())
		ON CONFLICT (category, brand, model) DO NOTHING
	`, uuid.NewSHA1(uuid.NameSpaceURL, []byte(demoSourceID)), demoBrand, demoModel)
	return err
}
