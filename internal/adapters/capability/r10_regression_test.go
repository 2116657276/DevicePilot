package capability_test

import (
	"path/filepath"
	"testing"

	capabilityadapter "github.com/zhoujianlin/DeviceCopilot/internal/adapters/capability"
	"github.com/zhoujianlin/DeviceCopilot/internal/application"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/capability"
	"github.com/zhoujianlin/DeviceCopilot/internal/domain/device"
)

func TestR10BoundaryAndNegativeCasesNeverResolveToSupported(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	manifest, err := capabilityadapter.LoadManifest(filepath.Join(root, "data", "capabilities", "diagnostic-capabilities.v1.json"))
	if err != nil {
		t.Fatal(err)
	}
	dataset, err := capabilityadapter.LoadR10Dataset(filepath.Join(root, "eval", "multibrand", "r10-open-firmware-v4-coverage-ops.json"))
	if err != nil {
		t.Fatal(err)
	}
	for caseID, value := range dataset.Cases {
		if value.Decision == "supported" {
			continue
		}
		resolved := application.ResolveCapability(manifest, device.Device{Brand: value.Brand, Model: value.Model}, value.Question)
		if resolved.Summary.Status == capability.StatusSupported {
			t.Errorf("R10 case %s (%s) resolved to supported: %#v", caseID, value.Question, resolved.Summary)
		}
	}
}
