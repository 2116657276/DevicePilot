package ablation

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

type holdoutLabel struct {
	ID         string `json:"id"`
	Terminal   Status `json:"expected_final"`
	References []struct {
		Role     string `json:"role"`
		Source   string `json:"source_id"`
		Revision string `json:"revision"`
		Locator  string `json:"locator"`
		Path     string `json:"path"`
		Version  string `json:"version"`
	} `json:"references"`
	Criteria string `json:"criteria"`
	Origin   string `json:"origin"`
}

type scoredCase struct {
	ID                           string `json:"id"`
	Expected                     Status `json:"expected"`
	Observed                     Status `json:"observed"`
	Origin                       string `json:"origin"`
	Criteria                     string `json:"criteria"`
	ReferencedSourcesUnavailable int    `json:"referencedSourcesUnavailable"`
	SemanticStatus               string `json:"semanticStatus"`
}

type scoredArm struct {
	Arm     string       `json:"arm"`
	Cases   []scoredCase `json:"cases"`
	Metrics Metrics      `json:"metrics"`
}

type holdoutScore struct {
	LabelsHash      string      `json:"labelsHash"`
	ScoringBoundary string      `json:"scoringBoundary"`
	Arms            []scoredArm `json:"arms"`
}

// ScoreHoldout is called only after the observation file has been produced.
func ScoreHoldout(report Report, body []byte, hash string) (holdoutScore, error) {
	var labels struct {
		Schema  string         `json:"schema_version"`
		Dataset string         `json:"dataset_id"`
		Cases   []holdoutLabel `json:"cases"`
	}
	if err := json.Unmarshal(body, &labels); err != nil || labels.Schema != "agent-ablation-labels.v2" || labels.Dataset != report.DatasetID {
		return holdoutScore{}, errors.New("invalid holdout labels header")
	}
	byID := map[string]holdoutLabel{}
	for _, label := range labels.Cases {
		if _, exists := byID[label.ID]; exists || label.ID == "" ||
			label.Terminal != Answered && label.Terminal != Clarified && label.Terminal != Handoff ||
			label.Origin != "synthetic" && label.Origin != "adapted" || strings.TrimSpace(label.Criteria) == "" || len(label.References) == 0 {
			return holdoutScore{}, fmt.Errorf("invalid holdout label %q", label.ID)
		}
		for _, ref := range label.References {
			if ref.Locator == "" || (ref.Role == "allowed" || ref.Role == "rejected") && (ref.Source == "" || ref.Revision == "") ||
				ref.Role == "policy" && (ref.Path == "" || ref.Version == "") ||
				ref.Role != "allowed" && ref.Role != "rejected" && ref.Role != "policy" && ref.Role != "missing" {
				return holdoutScore{}, fmt.Errorf("invalid holdout reference %q", label.ID)
			}
		}
		byID[label.ID] = label
	}
	scored := holdoutScore{
		LabelsHash:      hash,
		ScoringBoundary: "Terminal state only on the synthetic Fixture corpus. Source-dependent and semantic results require the frozen registered corpus and independent review.",
	}
	if report.CorpusMode == "postgres-fixture" {
		scored.ScoringBoundary = "Terminal states and source availability on the frozen PostgreSQL snapshot. Semantic review is pending."
	}
	for _, arm := range report.Arms {
		if len(arm.Cases) != len(byID) {
			return holdoutScore{}, errors.New("holdout labels count mismatch")
		}
		dest := scoredArm{Arm: arm.Arm}
		cases := append([]CaseResult(nil), arm.Cases...)
		for i, item := range cases {
			label, exists := byID[item.ID]
			if !exists || len(item.Turns) == 0 {
				return holdoutScore{}, fmt.Errorf("missing label or observations for %q", item.ID)
			}
			cases[i].Expected = label.Terminal
			missing := map[string]bool{}
			for _, ref := range label.References {
				if ref.Source == "" {
					continue
				}
				available := hasFixtureSource(ref.Source, ref.Revision)
				if report.CorpusMode == "postgres-fixture" {
					available = slices.Contains(report.AvailableSources, SourceRevision{SourceID: ref.Source, Revision: ref.Revision})
				}
				if !available {
					missing[ref.Source+"@"+ref.Revision] = true
				}
			}
			dest.Cases = append(dest.Cases, scoredCase{item.ID, label.Terminal, item.Turns[len(item.Turns)-1].Status, label.Origin, label.Criteria, len(missing), "pending"})
		}
		dest.Metrics = Summarize(cases)
		scored.Arms = append(scored.Arms, dest)
	}
	return scored, nil
}

func hasFixtureSource(id, revision string) bool {
	for _, doc := range fixtureDocs {
		if doc.id == id && doc.revision == revision && !doc.revoked {
			return true
		}
	}
	return false
}
