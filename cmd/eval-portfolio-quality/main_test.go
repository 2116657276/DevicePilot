package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadPortfolioArtifactsBindsPublishedRelease(t *testing.T) {
	artifacts, err := loadPortfolioArtifacts(
		filepath.Join("..", "..", "eval", "agent", "portfolio-quality-v1.json"),
		filepath.Join("..", "..", "data", "capabilities", "diagnostic-capabilities.v1.json"),
		filepath.Join("..", "..", "eval", "capability", "capability-release-v1.json"),
		filepath.Join("..", "..", "data", "capabilities", "diagnostic-runtime-release.v1.json"),
		filepath.Join("..", "..", "db", "migrations"),
	)
	if err != nil {
		t.Fatal(err)
	}
	if artifacts.Manifest.ManifestID != "r10-v4-initial" {
		t.Fatalf("manifest = %q", artifacts.Manifest.ManifestID)
	}
	if artifacts.Provenance.ReleaseID != "r10-v4-initial-2026-08-20" || artifacts.Provenance.ReleaseStatus != "published" {
		t.Fatalf("release provenance = %#v", artifacts.Provenance)
	}
	if artifacts.Provenance.SourceSnapshot != artifacts.Manifest.SourceSnapshot || artifacts.Provenance.ReviewSnapshot != artifacts.Manifest.ReviewSnapshot || artifacts.Provenance.EmbeddingSnapshot != artifacts.Manifest.EmbeddingSnapshot {
		t.Fatalf("snapshot provenance = %#v", artifacts.Provenance)
	}
	if artifacts.Provenance.ToolRegistryVersion != "knowledge.read.v1" || len(artifacts.Provenance.MigrationSHA256) != 64 || len(artifacts.Provenance.DatasetSHA256) != 64 || len(artifacts.Provenance.ReleaseSHA256) != 64 || len(artifacts.Provenance.ManifestSHA256) != 64 {
		t.Fatalf("incomplete provenance = %#v", artifacts.Provenance)
	}
	if artifacts.Provenance.VCSRevision == "unknown" && artifacts.Provenance.VCSState != "unknown" {
		t.Fatalf("unknown VCS revision must not claim a clean or dirty state: %#v", artifacts.Provenance)
	}
	if artifacts.Provenance.VCSState != "clean" && artifacts.Provenance.VCSState != "dirty" && artifacts.Provenance.VCSState != "unknown" {
		t.Fatalf("VCS state = %q", artifacts.Provenance.VCSState)
	}
}

func TestFinalizePortfolioReportHashIsStable(t *testing.T) {
	report := portfolioReport{
		SchemaVersion:  reportSchema,
		RunID:          "fixture-hash-test",
		DatasetVersion: reportSchema,
		Mode:           "fixture",
		Status:         "passed",
		Provenance:     portfolioProvenance{ManifestID: "manifest", ReleaseID: "release", ToolRegistryVersion: "knowledge.read.v1"},
	}
	if err := finalizePortfolioReportHash(&report); err != nil {
		t.Fatal(err)
	}
	first := report.ReportSHA256
	if len(first) != 64 || strings.Trim(first, "0123456789abcdef") != "" {
		t.Fatalf("report hash = %q", first)
	}
	if err := finalizePortfolioReportHash(&report); err != nil {
		t.Fatal(err)
	}
	if report.ReportSHA256 != first {
		t.Fatalf("hash changed from %q to %q", first, report.ReportSHA256)
	}
	report.ReportSHA256 = ""
	body, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if got := sha256Hex(body); got != first {
		t.Fatalf("payload hash = %q, want %q", got, first)
	}
}
