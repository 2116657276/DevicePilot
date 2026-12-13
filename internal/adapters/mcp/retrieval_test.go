package mcp

import (
	"slices"
	"sync"
	"testing"

	"github.com/2116657276/DevicePilot/internal/domain/identity"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
)

func TestRetrievalSummaryConcurrentProjection(t *testing.T) {
	var summary retrievalSummary
	if summary.snapshot() != nil {
		t.Fatal("unexpected observation before search")
	}
	summary.record(knowledge.RetrievalTextOnly, "")
	summary.record(knowledge.RetrievalHybrid, "")
	if summary.snapshot().Mode != knowledge.RetrievalHybrid {
		t.Fatal("hybrid should supersede text only")
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			summary.record(knowledge.RetrievalTextFallback, knowledge.EmbeddingQueueTimeout)
			summary.forRole(identity.RoleCustomer)
			summary.record(knowledge.RetrievalTextFallback, knowledge.EmbeddingQueueFull)
			summary.record(knowledge.RetrievalHybrid, "")
		})
	}
	wg.Wait()
	for _, role := range []identity.Role{identity.RoleAdmin, identity.RoleCustomer, identity.RoleTechnician, identity.RoleSupportAgent} {
		got := summary.forRole(role)
		if got.Mode != knowledge.RetrievalTextFallback {
			t.Fatalf("%s: %+v", role, got)
		}
		if role == identity.RoleAdmin || role == identity.RoleSupportAgent {
			if !slices.Equal(got.FallbackReasons, []knowledge.EmbeddingFailure{knowledge.EmbeddingQueueFull, knowledge.EmbeddingQueueTimeout}) {
				t.Fatalf("%s: %+v", role, got)
			}
			got.FallbackReasons[0] = ""
		} else if got.FallbackReasons != nil {
			t.Fatalf("%s: leaked reasons", role)
		}
	}
}
