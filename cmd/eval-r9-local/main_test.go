package main

import "testing"

func TestPercentileUsesNearestRankAndHandlesEmptyInput(t *testing.T) {
	if got := percentile(nil, 0.95); got != 0 {
		t.Fatalf("empty percentile = %v, want 0", got)
	}
	values := []float64{1, 2, 3, 4, 5}
	if got := percentile(values, 0.50); got != 3 {
		t.Fatalf("p50 = %v, want 3", got)
	}
	if got := percentile(values, 0.95); got != 5 {
		t.Fatalf("p95 = %v, want 5", got)
	}
}

func TestUniqueStringsPreservesFirstOccurrence(t *testing.T) {
	got := uniqueStrings([]string{"database", "api", "database", "api"})
	if len(got) != 2 || got[0] != "database" || got[1] != "api" {
		t.Fatalf("unique strings = %#v", got)
	}
}
