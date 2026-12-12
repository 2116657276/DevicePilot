package capability

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"

	"github.com/2116657276/DevicePilot/internal/application"
)

// LoadCapabilityReleaseDataset reads the deterministic release case set with
// the same strict JSON rules used for the active capability manifest.
func LoadCapabilityReleaseDataset(path string) (application.CapabilityReleaseDataset, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return application.CapabilityReleaseDataset{}, fmt.Errorf("read capability release dataset %s: %w", path, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var dataset application.CapabilityReleaseDataset
	if err := decoder.Decode(&dataset); err != nil {
		return application.CapabilityReleaseDataset{}, fmt.Errorf("decode capability release dataset %s: %w", path, err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return application.CapabilityReleaseDataset{}, fmt.Errorf("decode capability release dataset %s: %w", path, err)
	}
	if err := dataset.Validate(); err != nil {
		return application.CapabilityReleaseDataset{}, fmt.Errorf("validate capability release dataset %s: %w", path, err)
	}
	return dataset, nil
}

// LoadRuntimeCapabilityRelease reads the human-controlled runtime declaration.
// Candidate declarations are structurally valid but are rejected by the
// published-runtime validation gate.
func LoadRuntimeCapabilityRelease(path string) (application.RuntimeCapabilityRelease, error) {
	value, _, err := LoadRuntimeCapabilityReleaseWithDigest(path)
	return value, err
}

func LoadRuntimeCapabilityReleaseWithDigest(path string) (application.RuntimeCapabilityRelease, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return application.RuntimeCapabilityRelease{}, "", fmt.Errorf("read runtime capability release %s: %w", path, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var release application.RuntimeCapabilityRelease
	if err := decoder.Decode(&release); err != nil {
		return application.RuntimeCapabilityRelease{}, "", fmt.Errorf("decode runtime capability release %s: %w", path, err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return application.RuntimeCapabilityRelease{}, "", fmt.Errorf("decode runtime capability release %s: %w", path, err)
	}
	if err := release.ValidateDeclaration(); err != nil {
		return application.RuntimeCapabilityRelease{}, "", fmt.Errorf("validate runtime capability release %s: %w", path, err)
	}
	return release, fmt.Sprintf("%x", sha256.Sum256(data)), nil
}
