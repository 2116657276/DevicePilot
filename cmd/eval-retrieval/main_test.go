package main

import (
	"os"
	"testing"
)

func TestLoadDatasetRequiresAtLeastSixtyCases(t *testing.T) {
	path := t.TempDir() + "/dataset.json"
	data := `{"dataset_version":"test","title":"test","reviewer":"test","cases":[]}`
	if err := writeTestFile(path, data); err != nil {
		t.Fatal(err)
	}
	if _, err := loadDataset(path); err == nil {
		t.Fatal("expected dataset size validation")
	}
}

func TestNDCGAtUsesBinaryExpectedChunks(t *testing.T) {
	expected := map[string]struct{}{"chunk-a": {}, "chunk-b": {}}
	value := ndcgAt([]string{"chunk-b", "other", "chunk-a"}, expected, 3)
	if value <= 0 || value >= 1 {
		t.Fatalf("unexpected nDCG = %v", value)
	}
}

func TestPercentileIsStable(t *testing.T) {
	values := []float64{1, 2, 3, 4, 5}
	if got := percentile(values, 0.50); got != 3 {
		t.Fatalf("p50 = %v", got)
	}
	if got := percentile(values, 0.95); got != 5 {
		t.Fatalf("p95 = %v", got)
	}
}

func TestCaseFailedRequiresPositiveChunkAndAccessibleCitation(t *testing.T) {
	passing := CaseReport{ModelFilterPassed: true, VersionPassed: true, ExpectedChunkIDs: []string{"chunk"}, RecallAt10: 1, CitationAccessible: 1, CitationTotal: 1}
	if caseFailed(passing) {
		t.Fatal("expected complete case to pass")
	}
	missingChunk := passing
	missingChunk.RecallAt10 = 0
	if !caseFailed(missingChunk) {
		t.Fatal("expected missing positive chunk to fail")
	}
	inaccessibleCitation := passing
	inaccessibleCitation.CitationAccessible = 0
	if !caseFailed(inaccessibleCitation) {
		t.Fatal("expected inaccessible citation to fail")
	}
}

func writeTestFile(path, value string) error {
	return os.WriteFile(path, []byte(value), 0o600)
}
