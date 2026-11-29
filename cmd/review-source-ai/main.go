package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/zhoujianlin/DeviceCopilot/internal/application"
)

func main() {
	manifestPath := flag.String("manifest", "", "source registry manifest JSON")
	rawPath := flag.String("raw", "", "fixed local source snapshot")
	outputPath := flag.String("output", "", "redacted AI source review output")
	flag.Parse()
	if *manifestPath == "" || *rawPath == "" || *outputPath == "" {
		fatal("manifest, raw and output are required")
	}
	manifestData, err := os.ReadFile(*manifestPath)
	if err != nil {
		fatal("read manifest: %v", err)
	}
	manifest, err := application.ParseSourceManifest(manifestData)
	if err != nil {
		fatal("parse manifest: %v", err)
	}
	raw, err := os.ReadFile(*rawPath)
	if err != nil {
		fatal("read raw snapshot: %v", err)
	}
	decision := application.ReviewSourceForLocalAI(manifest, raw)
	encoded, err := json.MarshalIndent(decision, "", "  ")
	if err != nil {
		fatal("encode review: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(*outputPath), 0o750); err != nil {
		fatal("create output directory: %v", err)
	}
	if err := os.WriteFile(*outputPath, append(encoded, '\n'), 0o640); err != nil {
		fatal("write review: %v", err)
	}
	fmt.Printf("AI source review written: %s decision=%s reason=%s\n", *outputPath, decision.Decision, decision.Reason)
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
