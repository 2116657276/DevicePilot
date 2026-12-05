package main

import (
	"crypto/sha256"
	"fmt"
	"testing"
	"time"

	"github.com/2116657276/DevicePilot/internal/application"
	"github.com/2116657276/DevicePilot/internal/domain/capability"
	"github.com/2116657276/DevicePilot/internal/domain/knowledge"
	"github.com/google/uuid"
)

func TestFrozenBundleUsesCurrentApprovalAndPublishedChunkHash(t *testing.T) {
	hash := func(value []byte) string { return fmt.Sprintf("%x", sha256.Sum256(value)) }
	now := time.Now().UTC()
	original := []byte("approved source")
	content := "published evidence"
	chunkID, revisionID, reviewerID := uuid.New(), uuid.New(), uuid.New()
	source := application.SourceManifest{
		SourceID: sourceID, Revision: "v1", ContentSHA256: hash(original),
		Visibility: knowledge.VisibilityPublic, ReviewStatus: knowledge.ReviewApproved,
		AllowExternalProcessing: true, ReviewerID: &reviewerID, ReviewedAt: &now,
	}
	bundle := fixtureBundle{
		SourceID: sourceID, Revision: source.Revision, Original: original,
		ApprovalID: reviewerID, ReviewedAt: now.Add(-24 * time.Hour),
		Parsed: knowledge.ParsedDocument{
			RevisionID: revisionID, ContentSHA256: source.ContentSHA256, ParserVersion: "docling",
			Quality: knowledge.QualityReport{ModelMatched: true, LicenseRegistered: true},
			Chunks: []knowledge.Chunk{{
				ID: chunkID, RevisionID: revisionID, Title: "Title", Section: "Section",
				Content: content, ContentHash: hash([]byte(content)), Language: "en", ParserVersion: "docling",
			}},
			Embeddings: []knowledge.Embedding{{
				ChunkID: chunkID, Model: "BAAI/bge-m3", ModelVersion: "fixture",
				Dimensions: 1024, Vector: make([]float32, 1024), BatchID: "test", CreatedAt: now, Normalized: true,
			}},
		},
	}
	manifest := capability.Manifest{Capabilities: []capability.Capability{{
		ID: "test", Status: capability.StatusSupported, Scope: capability.Scope{Brand: "Voron", Model: "V2.4"},
		Evidence: []capability.EvidenceRef{{
			SourceID: sourceID, Revision: source.Revision, SourceSHA256: source.ContentSHA256,
			ChunkID: chunkID.String(), ChunkSHA256: hash([]byte(content)),
		}},
	}}}
	if err := validateBundle(bundle, source, manifest); err != nil {
		t.Fatalf("approved bundle: %v", err)
	}
	bundle.Parsed.Chunks[0].Content = "changed but internally consistent"
	bundle.Parsed.Chunks[0].ContentHash = hash([]byte(bundle.Parsed.Chunks[0].Content))
	if err := validateBundle(bundle, source, manifest); err == nil {
		t.Fatal("a different chunk passed the published hash check")
	}
}
