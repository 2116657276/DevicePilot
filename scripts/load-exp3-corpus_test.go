//go:build ignore

package main

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/google/uuid"
)

func TestSplitMarkdownPreservesLateMaintenanceEvidence(t *testing.T) {
	lines := make([]string, 18)
	for i := range lines {
		lines[i] = "- Inspect the frame and verify that each bracket sits flush against its supporting surface."
	}
	const maintenance = "- Inspect the PTFE tube for wear and replace it every 500 hours."
	lines = append(lines, maintenance)
	chunks := splitMarkdown("# Maintenance\n"+strings.Join(lines, "\n"), maxChunkChars)
	if len(strings.Join(lines[:len(lines)-1], "\n")) <= 1_000 || len(chunks) < 2 {
		t.Fatal("fixture must exercise a long single-newline list")
	}
	var hits []knowledge.SearchHit
	for _, chunk := range chunks {
		if chunk.Section != "Maintenance" || utf8.RuneCountInString(chunk.Content) > maxChunkChars {
			t.Fatalf("invalid chunk section or length: %#v", chunk)
		}
		hits = append(hits, knowledge.SearchHit{ChunkID: uuid.New(), Title: "Printer Service", Section: chunk.Section, Excerpt: chunk.Content})
	}
	decision := application.ApplyDirectEvidenceGate("PTFE replacement interval", hits)
	if decision.Decision != "supported" || !slices.ContainsFunc(decision.Hits, func(hit knowledge.SearchHit) bool {
		return strings.Contains(hit.Excerpt, maintenance)
	}) {
		t.Fatalf("late maintenance evidence was lost: %#v", decision)
	}
}

func TestSplitMarkdownBoundsLongUnicodeLine(t *testing.T) {
	const limit = 100
	line := strings.Repeat("校准", limit+5)
	chunks := splitMarkdown("# Calibration\n"+line, limit)
	var restored strings.Builder
	for _, chunk := range chunks {
		if !utf8.ValidString(chunk.Content) || utf8.RuneCountInString(chunk.Content) > limit {
			t.Fatalf("invalid chunk: %#v", chunk)
		}
		restored.WriteString(chunk.Content)
	}
	if restored.String() != line {
		t.Fatal("long line was truncated or altered")
	}
}
