package application_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	. "github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/identity"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/knowledge"
)

func TestParseSourceManifestRejectsUnknownFields(t *testing.T) {
	_, err := ParseSourceManifest([]byte(`{"source_id":"fixture","title":"Fixture","publisher":"Publisher","canonical_url":"https://example.test","retrieved_at":"2026-08-02T00:00:00Z","revision":"v1","license":"CC BY","allowed_use":"index","content_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","document_type":"manual","file_media_type":"text/plain","language":"en","visibility":"public","review_status":"approved","reviewer_id":"00000000-0000-0000-0000-000000000001","reviewed_at":"2026-08-02T00:00:00Z","unexpected":true}`))
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("unknown field error = %v", err)
	}
}

func TestParseSourceManifestPreservesExplicitProcessingAndScopeFlags(t *testing.T) {
	manifest, err := ParseSourceManifest([]byte(`{"source_id":"fixture","title":"Fixture","publisher":"Publisher","canonical_url":"https://example.test","terms_url":"https://example.test/terms","retrieved_at":"2026-08-02T00:00:00Z","revision":"v1","license":"CC BY","allowed_use":"index","content_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","applicable_brands":["Marlin"],"applicable_models":["Reference-1"],"knowledge_layer":"firmware_ecosystem","document_type":"manual","file_media_type":"text/plain","language":"en","allow_external_processing":false,"visibility":"public","review_status":"approved","reviewer_id":"00000000-0000-0000-0000-000000000001","reviewed_at":"2026-08-02T00:00:00Z"}`))
	if err != nil {
		t.Fatal(err)
	}
	if manifest.AllowExternalProcessing || manifest.TermsURL != "https://example.test/terms" || len(manifest.ApplicableBrands) != 1 || manifest.ApplicableBrands[0] != "Marlin" || len(manifest.ApplicableModels) != 1 || manifest.ApplicableModels[0] != "Reference-1" || manifest.KnowledgeLayer != knowledge.LayerFirmwareEcosystem {
		t.Fatalf("manifest flags/scope changed: %#v", manifest)
	}
	command := manifest.ToRegisterCommand(identity.User{}, "text/plain", []byte("fixture"))
	if command.KnowledgeLayer != knowledge.LayerFirmwareEcosystem {
		t.Fatalf("manifest layer was not forwarded to registration command: %q", command.KnowledgeLayer)
	}
}

func TestParseSourceManifestRejectsInvalidTermsURL(t *testing.T) {
	_, err := ParseSourceManifest([]byte(`{"source_id":"fixture","title":"Fixture","publisher":"Publisher","canonical_url":"https://example.test","terms_url":"file:///private/terms","retrieved_at":"2026-08-02T00:00:00Z","revision":"v1","license":"CC BY","allowed_use":"index","content_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","document_type":"manual","file_media_type":"text/plain","language":"en","visibility":"public","review_status":"pending"}`))
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("invalid terms URL error = %v", err)
	}
}

func TestParseSourceManifestRejectsInvalidFileMediaType(t *testing.T) {
	_, err := ParseSourceManifest([]byte(`{"source_id":"fixture","title":"Fixture","publisher":"Publisher","canonical_url":"https://example.test","retrieved_at":"2026-08-02T00:00:00Z","revision":"v1","license":"CC BY","allowed_use":"index","content_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","document_type":"manual","file_media_type":"plain-text","language":"en","visibility":"public","review_status":"pending"}`))
	if !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("invalid file media type error = %v", err)
	}
}

func TestCheckedInEnderSliceManifestsValidate(t *testing.T) {
	paths, err := filepath.Glob("../../data/source-registry/*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) < 10 {
		t.Fatalf("expected the fixed Ender-3 V2 manifest set, found %d files", len(paths))
	}
	for _, path := range paths {
		if filepath.Base(path) == "official-upstreams.json" {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		manifest, err := ParseSourceManifest(data)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		if strings.HasPrefix(manifest.SourceID, "creality-") || strings.HasPrefix(manifest.SourceID, "marlin-ender3-v2-") {
			if len(manifest.ApplicableBrands) != 1 || !strings.EqualFold(manifest.ApplicableBrands[0], "Creality") {
				t.Fatalf("%s uses a non-device brand scope: %#v", path, manifest.ApplicableBrands)
			}
			if len(manifest.ApplicableModels) == 0 || !strings.Contains(strings.Join(manifest.ApplicableModels, "\x00"), "Ender-3 V2") {
				t.Fatalf("%s is missing the Ender-3 V2 model scope: %#v", path, manifest.ApplicableModels)
			}
		}
	}
}
