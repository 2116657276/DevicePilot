package retrieval

import (
	"testing"

	"github.com/google/uuid"

	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

func TestScoreSeparatesDuplicateAndOutOfScopeCandidates(t *testing.T) {
	first, second, third, outsider := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	allowed := map[uuid.UUID]bool{first: true, second: true, third: true}
	hits := []knowledge.SearchHit{{ChunkID: first}, {ChunkID: first}, {ChunkID: outsider}}
	exact := []uuid.UUID{first, second}
	result := row{K: 2}
	if err := score(&result, hits, exact, allowed); err != nil {
		t.Fatal(err)
	}
	if !result.Shortage || result.Duplicates != 1 || result.OutOfScope != 1 || result.Recall == nil || *result.Recall != .5 {
		t.Fatalf("unexpected metrics: %+v", result)
	}
}

func TestScoreEmptyAndMalformedOracle(t *testing.T) {
	result := row{K: 5}
	if err := score(&result, nil, nil, nil); err != nil || result.Recall != nil || result.Shortage {
		t.Fatalf("empty exact scope must be N/A: %+v, %v", result, err)
	}
	allowedID := uuid.New()
	allowed := map[uuid.UUID]bool{allowedID: true}
	for _, exact := range [][]uuid.UUID{{allowedID, allowedID}, {uuid.New()}} {
		if err := score(&result, nil, exact, allowed); err == nil {
			t.Fatal("invalid oracle unexpectedly accepted")
		}
	}
}

func TestIndexedCandidatesDistinguishesZeroRowsAndMissingPlan(t *testing.T) {
	n, found, err := indexedCandidates([]byte(`[{"Plan":{"Plans":[{"Subplan Name":"CTE vector_indexed","Actual Rows":0}]}}]`))
	if n != 0 || !found || err != nil {
		t.Fatalf("expected an executed empty branch, got %d %v %v", n, found, err)
	}
	_, found, err = indexedCandidates([]byte(`[{"Plan":{"Plans":[{"Subplan Name":"CTE vector_candidates","Actual Rows":40}]}}]`))
	if found || err != nil {
		t.Fatalf("missing dedup plan accepted: %v %v", found, err)
	}
}
