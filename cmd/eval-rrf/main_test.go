package main

import "testing"

func TestAggregateChecksRequiresRRFScopeAndNoExternalProcessing(t *testing.T) {
	base := candidateReport{
		ManifestValid:       true,
		SnapshotHashMatches: true,
		ActiveRevision:      true,
		ReviewStatus:        "approved",
		ScopePassed:         true,
		ChunkCount:          1,
		NonEmptyChunks:      1,
		Embedding1024Count:  1,
		CitationTotal:       1,
		CitationAccessible:  1,
	}
	checks := aggregateChecks([]candidateReport{base}, isolationReport{Passed: true})
	if !checks.AllActiveApproved || !checks.AllScopesPassed {
		t.Fatalf("valid RRF candidate checks = %#v", checks)
	}
	base.AllowExternalProcess = true
	checks = aggregateChecks([]candidateReport{base}, isolationReport{Passed: true})
	if checks.AllActiveApproved {
		t.Fatal("externally processable RRF candidate must fail the local-only check")
	}
	base.AllowExternalProcess = false
	base.ScopePassed = false
	checks = aggregateChecks([]candidateReport{base}, isolationReport{Passed: true})
	if checks.AllScopesPassed {
		t.Fatal("brand/model-bound RRF candidate must fail the ecosystem scope check")
	}
}

func TestJSONStringArrayRejectsNonArray(t *testing.T) {
	if got := jsonStringArray([]byte(`{"brand":"Creality"}`)); got != nil {
		t.Fatalf("jsonStringArray(object) = %#v, want nil", got)
	}
	if got := jsonStringArray([]byte(`["reprap_firmware"]`)); len(got) != 1 || got[0] != "reprap_firmware" {
		t.Fatalf("jsonStringArray(array) = %#v", got)
	}
}

func TestIsolationRequiresEvidenceHit(t *testing.T) {
	if isolationChecksPass(isolationReport{}, 0) {
		t.Fatal("empty isolation result must not pass")
	}
	if !isolationChecksPass(isolationReport{}, 1) {
		t.Fatal("a clean RRF isolation hit should pass")
	}
}
