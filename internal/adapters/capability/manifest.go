package capability

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/zhoujianlin/DeviceCopilot/internal/domain"
	domaincapability "github.com/zhoujianlin/DeviceCopilot/internal/domain/capability"
)

func LoadManifest(path string) (domaincapability.Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return domaincapability.Manifest{}, fmt.Errorf("read capability manifest %s: %w", path, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var manifest domaincapability.Manifest
	if err := decoder.Decode(&manifest); err != nil {
		return domaincapability.Manifest{}, fmt.Errorf("decode capability manifest %s: %w", path, err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return domaincapability.Manifest{}, fmt.Errorf("decode capability manifest %s: %w", path, err)
	}
	if err := manifest.Validate(); err != nil {
		return domaincapability.Manifest{}, fmt.Errorf("validate capability manifest %s: %w", path, err)
	}
	return manifest, nil
}

type SourceRecord struct {
	SourceID                  string   `json:"source_id"`
	Revision                  string   `json:"revision"`
	License                   string   `json:"license"`
	AllowedUse                string   `json:"allowed_use"`
	ContentSHA256             string   `json:"content_sha256"`
	ApplicableBrands          []string `json:"applicable_brands"`
	ApplicableModels          []string `json:"applicable_models"`
	ApplicableFirmwareFamily  []string `json:"applicable_firmware_families"`
	ApplicableFirmwareVersion []string `json:"applicable_firmware_versions"`
	KnowledgeLayer            string   `json:"knowledge_layer"`
	ReviewStatus              string   `json:"review_status"`
	ReviewerID                string   `json:"reviewer_id"`
	ReviewedAt                string   `json:"reviewed_at"`
}

func LoadSourceRegistryDir(path string) (map[string]SourceRecord, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, fmt.Errorf("read source registry %s: %w", path, err)
	}
	result := make(map[string]SourceRecord)
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		filePath := filepath.Join(path, entry.Name())
		data, err := os.ReadFile(filePath)
		if err != nil {
			return nil, fmt.Errorf("read source registry record %s: %w", filePath, err)
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		var record SourceRecord
		if err := decoder.Decode(&record); err != nil {
			return nil, fmt.Errorf("decode source registry record %s: %w", filePath, err)
		}
		if err := ensureJSONEOF(decoder); err != nil {
			return nil, fmt.Errorf("decode source registry record %s: %w", filePath, err)
		}
		if strings.TrimSpace(record.SourceID) == "" {
			continue
		}
		if _, exists := result[record.SourceID]; exists {
			return nil, fmt.Errorf("%w: duplicate source registry source_id %q", domain.ErrValidation, record.SourceID)
		}
		result[record.SourceID] = record
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("%w: source registry %s is empty", domain.ErrValidation, path)
	}
	return result, nil
}

func ValidateAgainstSourceRegistry(manifest domaincapability.Manifest, records map[string]SourceRecord) error {
	if err := manifest.Validate(); err != nil {
		return err
	}
	for _, value := range manifest.Capabilities {
		for _, evidence := range value.Evidence {
			record, exists := records[evidence.SourceID]
			if !exists || strings.TrimSpace(record.Revision) == "" || record.Revision != evidence.Revision || record.License == "" || record.AllowedUse == "" || !validSHA256(record.ContentSHA256) || record.ContentSHA256 != evidence.SourceSHA256 || record.ReviewStatus != "approved" || strings.TrimSpace(record.ReviewerID) == "" || strings.TrimSpace(record.ReviewedAt) == "" || len(record.ApplicableBrands) == 0 || len(record.ApplicableModels) == 0 || len(record.ApplicableFirmwareFamily) == 0 || !scopeContains(record.ApplicableBrands, value.Scope.Brand) || !scopeContainsModels(record.ApplicableModels, value.Scope.Model, value.Scope.ModelAliases) || !scopeContains(record.ApplicableFirmwareFamily, value.Scope.FirmwareFamily) || strings.TrimSpace(record.KnowledgeLayer) != "" && record.KnowledgeLayer != value.Scope.KnowledgeLayer {
				return fmt.Errorf("%w: source provenance mismatch for %s", domain.ErrConflict, evidence.SourceID)
			}
		}
	}
	return nil
}

func scopeContains(values []string, target string) bool {
	target = compactScope(target)
	if target == "" {
		return false
	}
	for _, value := range values {
		if compactScope(value) == target {
			return true
		}
	}
	return false
}

func scopeContainsModels(values []string, model string, aliases []string) bool {
	if scopeContains(values, model) {
		return true
	}
	for _, alias := range aliases {
		if scopeContains(values, alias) {
			return true
		}
	}
	return false
}

func compactScope(value string) string {
	return strings.NewReplacer(" ", "", "-", "", "_", "", ".", "").Replace(strings.ToLower(strings.TrimSpace(value)))
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return fmt.Errorf("%w: multiple JSON values", domain.ErrValidation)
		}
		return err
	}
	return nil
}

func validSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		if !(char >= '0' && char <= '9') && !(char >= 'a' && char <= 'f') && !(char >= 'A' && char <= 'F') {
			return false
		}
	}
	return true
}
