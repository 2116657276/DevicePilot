package application

import (
	"testing"

	"github.com/google/uuid"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain/capability"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/diagnosis"
)

func TestAssessEvidenceSeparatesMissingAndConflict(t *testing.T) {
	resolution := CapabilityResolution{Summary: diagnosis.CapabilitySummary{Status: capability.StatusSupported, CapabilityID: "capability-1"}}
	missing := assessEvidence(&resolution, nil)
	if missing.Status != "missing" || missing.RequiredCitationCount != 1 {
		t.Fatalf("unexpected missing assessment: %#v", missing)
	}

	documentID := uuid.New()
	first := diagnosis.Citation{DocumentID: documentID, RevisionID: uuid.New(), Title: "Manual", Section: "Safety", SourceURL: "https://example.com/manual", Excerpt: "excerpt"}
	second := first
	second.RevisionID = uuid.New()
	conflict := assessEvidence(&resolution, []diagnosis.Citation{first, second})
	if conflict.Status != "conflict" || conflict.CitationCount != 2 {
		t.Fatalf("unexpected conflict assessment: %#v", conflict)
	}

	sufficient := assessEvidence(&resolution, []diagnosis.Citation{first})
	if sufficient.Status != "sufficient" {
		t.Fatalf("unexpected sufficient assessment: %#v", sufficient)
	}
}
