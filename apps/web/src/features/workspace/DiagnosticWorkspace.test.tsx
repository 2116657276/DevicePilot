import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { api, ApiError, type DiagnosticResult, type User } from "../../api/client";
import { DiagnosticWorkspace } from "./DiagnosticWorkspace";

const user: User = {
  id: "00000000-0000-0000-0000-000000000001",
  email: "customer@example.com",
  displayName: "Customer",
  role: "customer",
};

function renderWorkspace() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <DiagnosticWorkspace auth={{ token: "session-token", user }} />
    </QueryClientProvider>,
  );
}

describe("DiagnosticWorkspace", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    vi.spyOn(api, "listWorkOrders").mockResolvedValue({ items: [], nextCursor: "", summary: { total: 0, active: 0, urgent: 0, unassigned: 0 } });
    vi.spyOn(api, "listDeviceDiagnosticCapabilities").mockResolvedValue({ items: [] });
  });

  it("explains a device query failure and offers a retry", async () => {
    vi.spyOn(api, "listDevices").mockRejectedValue(new ApiError("设备服务不可用", { code: "dependency_unavailable", status: 503 }));

    renderWorkspace();

    expect(await screen.findByText("设备列表暂时不可用")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试设备列表" })).toBeInTheDocument();
  });

  it("explains a work-order query failure without hiding the diagnostic composer", async () => {
    vi.spyOn(api, "listDevices").mockResolvedValue({ items: [], nextCursor: "" });
    vi.spyOn(api, "listWorkOrders").mockRejectedValue(new ApiError("工单服务不可用", { code: "dependency_unavailable", status: 503 }));

    renderWorkspace();

    expect(await screen.findByText("工单列表暂时不可用")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "开始受控诊断" })).toBeInTheDocument();
  });

  it("continues follow-up questions in the same diagnostic session", async () => {
    const device = { id: "device-1", ownerId: user.id, brand: "Creality", model: "Ender-3 V2", createdAt: "2026-08-20T00:00:00Z" };
    const result = {
      schemaVersion: "agent.result.v1",
      summary: "需要补充错误码后继续判断。",
      evidence: ["已读取当前型号的可访问资料。"],
      steps: ["保持设备安全状态。"],
      userSteps: [],
      professionalSteps: [],
      risks: [],
      uncertainty: [],
      missingInformation: ["请确认屏幕显示的实际错误码。"],
      confirmedInformation: ["已确认设备型号为 Ender-3 V2。"],
      nextQuestions: ["请确认屏幕显示的实际错误码。"],
      shouldEscalate: false,
      citations: [],
    } as DiagnosticResult;
    vi.spyOn(api, "listDevices").mockResolvedValue({ items: [device], nextCursor: "" });
    vi.spyOn(api, "createDiagnosticSession").mockResolvedValue({ id: "session-1", deviceId: device.id, status: "active", createdAt: device.createdAt } as never);
    vi.spyOn(api, "getDiagnosticSessionHistory").mockResolvedValue({ session: { id: "session-1", deviceId: device.id, status: "active", createdAt: device.createdAt }, messages: [], nextCursor: 0 });
    const send = vi.spyOn(api, "sendDiagnosticMessage").mockResolvedValue(result);

    renderWorkspace();
    fireEvent.change(screen.getByLabelText("诊断问题"), { target: { value: "请确认错误码后继续判断。" } });
    await waitFor(() => expect(screen.getByRole("button", { name: "开始受控诊断" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "开始受控诊断" }));
    await waitFor(() => expect(api.createDiagnosticSession).toHaveBeenCalledWith("session-token", device.id));
    await waitFor(() => expect(send).toHaveBeenCalledWith("session-token", "session-1", expect.any(String), [], expect.any(String)));

    fireEvent.click(await screen.findByRole("button", { name: "请确认屏幕显示的实际错误码。" }));
    expect(screen.getByLabelText("诊断问题")).toHaveValue("请确认屏幕显示的实际错误码。");
    fireEvent.click(screen.getByRole("button", { name: "继续诊断" }));
    await waitFor(() => expect(send).toHaveBeenCalledTimes(2));
    expect(send.mock.calls[1]?.[1]).toBe("session-1");
  });

  it("uses registered devices and lets the user begin a fresh diagnostic session", async () => {
    const device = { id: "device-voron", ownerId: user.id, brand: "Voron", model: "V2.4", createdAt: "2026-08-20T00:00:00Z" };
    vi.spyOn(api, "listDevices").mockResolvedValue({ items: [device], nextCursor: "" });
    vi.spyOn(api, "listDeviceDiagnosticCapabilities").mockResolvedValue({ items: [{ capabilityId: "voron-v24-klipper-configuration-organization", intent: "configuration_organization", intentLabel: "配置组织", firmwareFamily: "klipper", knowledgeLayer: "exact_model", riskLevel: "low" }] });
    vi.spyOn(api, "createDiagnosticSession").mockResolvedValue({ id: "session-voron", deviceId: device.id, status: "active", createdAt: device.createdAt } as never);
    vi.spyOn(api, "getDiagnosticSessionHistory").mockResolvedValue({ session: { id: "session-voron", deviceId: device.id, status: "active", createdAt: device.createdAt }, messages: [], nextCursor: 0 });
    let resolveOldDiagnosis!: (result: DiagnosticResult) => void;
    const send = vi.spyOn(api, "sendDiagnosticMessage").mockImplementationOnce(
      () => new Promise<DiagnosticResult>((resolve) => { resolveOldDiagnosis = resolve; }),
    );

    renderWorkspace();

    expect(await screen.findByText("当前已发布能力")).toBeInTheDocument();
    expect(screen.getAllByText("Voron · V2.4").length).toBeGreaterThan(0);
    await waitFor(() => expect(api.listDeviceDiagnosticCapabilities).toHaveBeenCalledWith("session-token", device.id));
    expect(await screen.findByText("配置组织 · Klipper")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("诊断问题"), { target: { value: "Klipper 配置如何组织？" } });
    await waitFor(() => expect(screen.getByRole("button", { name: "开始受控诊断" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "开始受控诊断" }));
    await waitFor(() => expect(api.createDiagnosticSession).toHaveBeenCalledWith("session-token", device.id));
    await waitFor(() => expect(send).toHaveBeenCalledTimes(1));

    fireEvent.click(screen.getByRole("button", { name: "新建诊断" }));
    expect(screen.getByRole("button", { name: "开始受控诊断" })).toBeInTheDocument();
    await act(async () => {
      resolveOldDiagnosis({ schemaVersion: "agent.result.v1", summary: "上一轮迟到的建议", evidence: [], steps: ["保持安全状态"], risks: [], uncertainty: [], shouldEscalate: false, citations: [] });
    });
    expect(screen.queryByText("上一轮迟到的建议")).not.toBeInTheDocument();
    send.mockResolvedValue({ schemaVersion: "agent.result.v1", summary: "新会话建议", evidence: [], steps: ["保持安全状态"], risks: [], uncertainty: [], shouldEscalate: false, citations: [] });

    fireEvent.change(screen.getByLabelText("诊断问题"), { target: { value: "重新开始后，Klipper 配置应如何整理？" } });
    await waitFor(() => expect(screen.getByRole("button", { name: "开始受控诊断" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "开始受控诊断" }));
    await waitFor(() => expect(api.createDiagnosticSession).toHaveBeenCalledTimes(2));
    expect(api.createDiagnosticSession).toHaveBeenLastCalledWith("session-token", device.id);
  });

  it("offers an explicit retry after a diagnosis request fails", async () => {
    const device = { id: "device-retry", ownerId: user.id, brand: "Voron", model: "V2.4", createdAt: "2026-08-20T00:00:00Z" };
    const result = { schemaVersion: "agent.result.v1", summary: "重试后得到的受控建议", evidence: [], steps: [], userSteps: [], professionalSteps: [], risks: [], uncertainty: [], shouldEscalate: false, citations: [] } as DiagnosticResult;
    vi.spyOn(api, "listDevices").mockResolvedValue({ items: [device], nextCursor: "" });
    vi.spyOn(api, "createDiagnosticSession").mockResolvedValue({ id: "session-retry", deviceId: device.id, status: "active", createdAt: device.createdAt } as never);
    vi.spyOn(api, "getDiagnosticSessionHistory").mockResolvedValue({ session: { id: "session-retry", deviceId: device.id, status: "active", createdAt: device.createdAt }, messages: [], nextCursor: 0 });
    const send = vi.spyOn(api, "sendDiagnosticMessage").mockRejectedValueOnce(new ApiError("诊断服务暂时不可用", { code: "dependency_unavailable", status: 503 })).mockResolvedValueOnce(result);

    renderWorkspace();
    fireEvent.change(screen.getByLabelText("诊断问题"), { target: { value: "Klipper 配置如何组织？" } });
    await waitFor(() => expect(screen.getByRole("button", { name: "开始受控诊断" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "开始受控诊断" }));

    expect(await screen.findByText("诊断依赖暂不可用，当前结果应转人工处理")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "重试上一轮" }));
    await waitFor(() => expect(send).toHaveBeenCalledTimes(2));
    expect(await screen.findByText("重试后得到的受控建议")).toBeInTheDocument();
  });
});
