import { fireEvent, render, screen } from "@testing-library/react";
import type { ComponentProps } from "react";
import { describe, expect, it, vi } from "vitest";
import { ApiError, type Device, type DeviceDiagnosticCapability } from "../../api/client";
import { DeviceContext } from "./DeviceContext";

const device = { id: "device-1", ownerId: "user-1", brand: "Creality", model: "Ender-3 S1", createdAt: "2026-08-28T00:00:00Z" } as Device;
const capability = { capabilityId: "ender3-s1-firmware-board-compatibility", intent: "firmware_board_compatibility", intentLabel: "固件/主板兼容性", firmwareFamily: "marlin", knowledgeLayer: "exact_model", riskLevel: "high" } as DeviceDiagnosticCapability;

function renderContext(overrides: Partial<ComponentProps<typeof DeviceContext>> = {}) {
  return render(<DeviceContext device={device} loading={false} capabilities={[]} capabilitiesLoading={false} onRetry={vi.fn()} onRetryCapabilities={vi.fn()} {...overrides} />);
}

describe("DeviceContext", () => {
  it("exposes a retry action when the device query fails", () => {
    const onRetry = vi.fn();
    renderContext({ error: new ApiError("设备服务不可用", { code: "dependency_unavailable", status: 503 }), onRetry });

    fireEvent.click(screen.getByRole("button", { name: "重试设备列表" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it("renders server-projected capabilities without inferring them locally", () => {
    renderContext({ capabilities: [capability] });

    expect(screen.getByText("固件/主板兼容性 · Marlin")).toBeInTheDocument();
  });
});
