package mcp

import (
	"strings"
	"testing"
	"time"
)

func TestEnvelopeResultRemovesOversizedItemsAndMarksTruncated(t *testing.T) {
	server := Server{now: func() time.Time { return time.Date(2026, 8, 2, 12, 0, 0, 0, time.UTC) }}
	envelope := readEnvelope{
		SchemaVersion: KnowledgeSchemaVersion,
		ToolCallID:    "call-1",
		RetrievedAt:   server.now(),
		Items: []any{
			map[string]any{"excerpt": strings.Repeat("x", 2048)},
		},
		Citations:    []citation{{SourceID: "fixture", ChunkID: "chunk-1"}},
		AccessFilter: "owner_and_visibility",
	}

	result := server.envelopeResult(envelope, 512)
	structured, ok := result.StructuredContent.(readEnvelope)
	if !ok {
		t.Fatalf("structured content type = %T", result.StructuredContent)
	}
	if !structured.Truncated {
		t.Fatal("oversized result was not marked truncated")
	}
	if len(structured.Items) != 0 || len(structured.Citations) != 0 {
		t.Fatalf("oversized result retained evidence: items=%d citations=%d", len(structured.Items), len(structured.Citations))
	}
}

func TestToolDefinitionsRemainReadOnlyAndClosed(t *testing.T) {
	server := Server{}
	definitions := server.toolDefinitions()
	if len(definitions) != 7 {
		t.Fatalf("tool count = %d, want 7", len(definitions))
	}
	for _, definition := range definitions {
		if definition.Annotations["readOnlyHint"] != true || definition.Annotations["destructiveHint"] != false {
			t.Fatalf("unsafe tool annotations for %s: %#v", definition.Name, definition.Annotations)
		}
		if definition.InputSchema["additionalProperties"] != false {
			t.Fatalf("tool %s permits unknown properties", definition.Name)
		}
	}
}
