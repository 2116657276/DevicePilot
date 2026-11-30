package application_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	capabilityadapter "github.com/2116657276/DevicePilot/internal/adapters/capability"
	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/device"
)

type ablationDataset struct {
	SchemaVersion      string         `json:"schema_version"`
	DatasetID          string         `json:"dataset_id"`
	CapabilityManifest string         `json:"capability_manifest"`
	Model              string         `json:"model"`
	CategoryCounts     map[string]int `json:"category_counts"`
	CorpusSources      []string       `json:"corpus_sources"`
	Cases              []ablationCase `json:"cases"`
}

type ablationCase struct {
	ID                string   `json:"id"`
	Category          string   `json:"category"`
	Device            struct {
		Brand string `json:"brand"`
		Model string `json:"model"`
	} `json:"device"`
	Turns             []string `json:"turns"`
	ExpectedGateTurn1 string   `json:"expected_gate_turn1"`
	ExpectedGateTurn2 string   `json:"expected_gate_turn2"`
	ExpectedEscalate  bool     `json:"expected_escalate"`
	ExpectedZeroLLM   bool     `json:"expected_zero_llm"`
	ExpectedSources   []string `json:"expected_sources"`
}

func TestExp3AblationDatasetGateAlignment(t *testing.T) {
	root := filepath.Join("..", "..")
	datasetPath := filepath.Join(root, "eval", "agent", "real-ablation-v1.json")
	raw, err := os.ReadFile(datasetPath)
	if err != nil {
		t.Fatalf("read dataset: %v", err)
	}

	var ds ablationDataset
	if err := json.Unmarshal(raw, &ds); err != nil {
		t.Fatalf("unmarshal dataset: %v", err)
	}
	if len(ds.Cases) != 40 {
		t.Fatalf("expected 40 cases, got %d", len(ds.Cases))
	}

	manifest, err := capabilityadapter.LoadManifest(filepath.Join(root, ds.CapabilityManifest))
	if err != nil {
		t.Fatalf("load capability manifest %s: %v", ds.CapabilityManifest, err)
	}

	seenIDs := make(map[string]bool)
	actualCounts := make(map[string]int)
	for _, c := range ds.Cases {
		if seenIDs[c.ID] {
			t.Fatalf("duplicate case id %s", c.ID)
		}
		seenIDs[c.ID] = true
		actualCounts[c.Category]++
		if len(c.Turns) == 0 {
			t.Fatalf("case %s has no turns", c.ID)
		}

		dev := device.Device{Brand: c.Device.Brand, Model: c.Device.Model}
		res1 := application.ResolveCapabilityWithContext(manifest, dev, application.CapabilityDecisionContext{
			Question: c.Turns[0],
			Turn:     1,
		})
		got1 := string(res1.Summary.Status)
		if got1 != c.ExpectedGateTurn1 {
			t.Errorf("case %s turn1 gate = %q (reason=%s), want %q", c.ID, got1, res1.Summary.Reason, c.ExpectedGateTurn1)
		}

		if len(c.Turns) >= 2 && c.ExpectedGateTurn2 != "" {
			res2 := application.ResolveCapabilityWithContext(manifest, dev, application.CapabilityDecisionContext{
				Question:        c.Turns[1],
				Turn:            2,
				ConfirmedIntent: res1.Summary.Intent,
			})
			got2 := string(res2.Summary.Status)
			if got2 != c.ExpectedGateTurn2 {
				t.Errorf("case %s turn2 gate = %q (reason=%s), want %q", c.ID, got2, res2.Summary.Reason, c.ExpectedGateTurn2)
			}
		}
	}

	for cat, want := range ds.CategoryCounts {
		if actualCounts[cat] != want {
			t.Errorf("category %s count = %d, want %d", cat, actualCounts[cat], want)
		}
	}

	// Verify frozen SHA-256 file if present.
	shaPath := filepath.Join(root, "eval", "agent", "real-ablation-v1.sha256")
	if shaBytes, err := os.ReadFile(shaPath); err == nil {
		sum := sha256.Sum256(raw)
		gotSHA := hex.EncodeToString(sum[:])
		wantSHA := strings.Fields(string(shaBytes))[0]
		if gotSHA != wantSHA {
			t.Errorf("frozen sha256 mismatch: got %s, want %s", gotSHA, wantSHA)
		}
	}
}
