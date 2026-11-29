import { describe, expect, it } from "vitest";
import { firmwareLabel, streamLabel, workOrderStatus } from "./workspaceLabels";

describe("workspace labels", () => {
  it("keeps status and stream labels deterministic", () => {
    expect(streamLabel("connected")).toBe("流已连接");
    expect(streamLabel("fallback")).toBe("历史补偿中");
    expect(workOrderStatus("processing")).toBe("处理中");
  });

  it("keeps firmware labels deterministic", () => {
    expect(firmwareLabel("marlin")).toBe("Marlin");
  });
});
