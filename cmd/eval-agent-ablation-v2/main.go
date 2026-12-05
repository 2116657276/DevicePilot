package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/2116657276/DevicePilot/internal/eval/ablation"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	mode := flag.String("mode", "fixture", "evaluation mode (fixture or postgres-fixture)")
	input := flag.String("dataset", "eval/agent/ablation-v2-contract.json", "input dataset JSON")
	inputHash := flag.String("dataset-sha256", "", "required frozen hash for holdout or historical input")
	labelsPath := flag.String("labels", "", "frozen labels, loaded only after both arms finish")
	labelsHash := flag.String("labels-sha256", "", "frozen hash for holdout labels")
	output := flag.String("output", "", "new output directory (required)")
	node := flag.String("node", "node", "local Node 26 executable")
	entry := flag.String("pi-entry", "services/agent-runtime/dist/fixture-server.js", "already built Pi Fixture entry")
	manifest := flag.String("manifest", "data/capabilities/diagnostic-capabilities.v1.json", "frozen capability manifest for postgres-fixture")
	flag.Parse()
	if (*mode != "fixture" && *mode != "postgres-fixture") || *output == "" || (*labelsPath == "") != (*labelsHash == "") {
		return errors.New("expected fixture mode, a new output directory, and both label flags when scoring holdout")
	}
	body, hash, err := readFrozen(*input, *inputHash)
	if err != nil {
		return err
	}
	dataset, err := decodeDataset(body, *inputHash)
	if err != nil {
		return err
	}
	if *labelsPath != "" && dataset.Schema != ablation.HoldoutSchema {
		return errors.New("separate labels require holdout input")
	}
	entryPath, err := filepath.Abs(*entry)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(*output), 0o750); err != nil {
		return err
	}
	if err := os.Mkdir(*output, 0o750); err != nil {
		return fmt.Errorf("create new run directory: %w", err)
	}
	bounded, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var report ablation.Report
	var runErr error
	if *mode == "postgres-fixture" {
		report, runErr = ablation.RunPostgresFixture(bounded, dataset, hash, *node, entryPath,
			os.Getenv("ABLATION_DATABASE_URL"), os.Getenv("AI_SERVICE_URL"), os.Getenv("INTERNAL_SHARED_SECRET"), *manifest)
	} else {
		report, runErr = ablation.RunFixture(bounded, dataset, hash, *node, entryPath)
	}
	if err := writeJSON(*output, "observations.json", report); err != nil {
		return err
	}
	if runErr != nil {
		return runErr
	}
	if dataset.Schema == "devicepilot.eval.ablation.v1" {
		score, err := ablation.ScoreHistorical(report, body)
		if err != nil {
			return err
		}
		if err := writeJSON(*output, "historical-scores.json", score); err != nil {
			return err
		}
	}
	if *labelsPath != "" {
		rawLabels, labelDigest, err := readFrozen(*labelsPath, *labelsHash)
		if err != nil {
			return err
		}
		scored, err := ablation.ScoreHoldout(report, rawLabels, labelDigest)
		if err != nil {
			return err
		}
		if err := writeJSON(*output, "holdout-scores.json", scored); err != nil {
			return err
		}
	}
	fmt.Printf("%s: %d cases per arm, %d gate failures. Evidence: %s\n", dataset.ID, len(dataset.Cases), len(report.GateFailures), *output)
	if len(report.GateFailures) != 0 {
		return fmt.Errorf("Fixture gate failed, see observations.json")
	}
	return nil
}

func readFrozen(path, expected string) ([]byte, string, error) {
	value, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(value)
	hash := hex.EncodeToString(sum[:])
	if expected != "" && hash != strings.ToLower(expected) {
		return nil, "", fmt.Errorf("frozen hash mismatch for %s", filepath.Base(path))
	}
	return value, hash, nil
}

func decodeDataset(body []byte, frozenHash string) (ablation.Dataset, error) {
	var dataset ablation.Dataset
	if json.Unmarshal(body, &dataset) != nil || dataset.ID == "" || len(dataset.Cases) == 0 {
		return dataset, errors.New("invalid dataset header")
	}
	switch dataset.Schema {
	case ablation.ContractSchema:
	case ablation.HoldoutSchema, "devicepilot.eval.ablation.v1":
		if frozenHash == "" {
			return dataset, errors.New("holdout and historical inputs require a frozen SHA-256")
		}
	default:
		return dataset, fmt.Errorf("unsupported dataset schema: %s", dataset.Schema)
	}
	allowedChecks := map[string]bool{"": true, "boundary": true, "positive": true, "mixed": true, "replay": true,
		"runtime_timeout": true, "mcp_timeout": true, "protocol_error": true, "clarification": true, "no_evidence": true,
	}
	seen := map[string]bool{}
	for index, item := range dataset.Cases {
		if seen[item.ID] || item.ID == "" || item.Category == "" || item.Device.Brand == "" || item.Device.Model == "" ||
			len(item.Turns) == 0 || len(item.Turns) > 20 || !allowedChecks[item.Check] || item.Check != "" && dataset.Schema != ablation.ContractSchema {
			return dataset, fmt.Errorf("invalid case at index %d", index)
		}
		for _, question := range item.Turns {
			if strings.TrimSpace(question) == "" || len([]rune(question)) > 6000 {
				return dataset, fmt.Errorf("invalid case turn at index %d", index)
			}
		}
		seen[item.ID] = true
	}
	return dataset, nil
}

func writeJSON(directory, filename string, value any) error {
	encoded, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, filename), append(encoded, '\n'), 0o640)
}
