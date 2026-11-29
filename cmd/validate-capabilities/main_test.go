package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunValidatesInitialManifest(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"--manifest", filepath.Join("..", "..", "data", "capabilities", "diagnostic-capabilities.v1.json"),
		"--dataset", filepath.Join("..", "..", "eval", "multibrand", "r10-open-firmware-v4-coverage-ops.json"),
		"--source-registry", filepath.Join("..", "..", "data", "source-registry"),
		"--release-dataset", filepath.Join("..", "..", "eval", "capability", "capability-release-v1.json"),
		"--runtime-release", filepath.Join("..", "..", "data", "capabilities", "diagnostic-runtime-release.v1.json"),
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() exit code = %d, stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "capabilities=3") || stderr.Len() != 0 {
		t.Fatalf("stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}

func TestRunRejectsChangedChunkHashWithoutPrintingManifest(t *testing.T) {
	manifestPath := filepath.Join("..", "..", "data", "capabilities", "diagnostic-capabilities.v1.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	changed := bytes.Replace(data, []byte("688f25ebafced713ed749f5dbf6aa42d3beda9cc3ef9aef1dd3f17d5c337871c"), []byte("0000000000000000000000000000000000000000000000000000000000000000"), 1)
	directory := t.TempDir()
	changedPath := filepath.Join(directory, "manifest.json")
	if err := os.WriteFile(changedPath, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"--manifest", changedPath}, &stdout, &stderr)
	if code == 0 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "invalid") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}

func TestRunRejectsCandidateRuntimeRelease(t *testing.T) {
	directory := t.TempDir()
	releasePath := filepath.Join(directory, "runtime-release.json")
	release := `{
  "schema_version": "capability-runtime-release.v1",
  "release_id": "candidate-release",
  "status": "candidate",
  "manifest_id": "r10-v4-initial",
  "dataset_version": "r10-open-firmware-v4-coverage-ops",
  "manifest_content_hash": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "case_set_hash": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
  "source_snapshot": "7b4a8354bd42d194147a6fee8781229e0950292873ff1c704186eddf7ee257b7",
  "review_snapshot": "110c4e9b260db3000e45e4bc6899bf1c4bf3729aa6d90ffc35b009c524bd8e81",
  "embedding_snapshot": "5617a9f61b028005a4858fdac845db406aefb181",
  "runtime_version": "go-capability-resolver.v3",
  "model_version": "not_used_deterministic_release",
  "prompt_version": "not_used_deterministic_release",
  "tool_registry_version": "knowledge.read.v1"
}`
	if err := os.WriteFile(releasePath, []byte(release), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{
		"--manifest", filepath.Join("..", "..", "data", "capabilities", "diagnostic-capabilities.v1.json"),
		"--dataset", filepath.Join("..", "..", "eval", "multibrand", "r10-open-firmware-v4-coverage-ops.json"),
		"--source-registry", filepath.Join("..", "..", "data", "source-registry"),
		"--release-dataset", filepath.Join("..", "..", "eval", "capability", "capability-release-v1.json"),
		"--runtime-release", releasePath,
	}, &stdout, &stderr)
	if code == 0 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "runtime capability release") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
}
