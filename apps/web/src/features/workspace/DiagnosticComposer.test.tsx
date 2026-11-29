import { fireEvent, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { api, type Device } from "../../api/client";
import { DiagnosticComposer, type DiagnosticComposerProps } from "./DiagnosticComposer";

const device = { id: "device-1", ownerId: "user-1", brand: "Creality", model: "Ender-3 S1", createdAt: "2026-08-28T00:00:00Z" } as Device;

function renderComposer(overrides: Partial<DiagnosticComposerProps> = {}) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const props: DiagnosticComposerProps = {
    token: "session-token",
    selectedDevice: device,
    selectedDeviceId: device.id,
    sessionId: undefined,
    streamState: "idle",
    question: "",
    onQuestionChange: vi.fn(),
    selectedAttachmentIds: [],
    onAttachmentSelectionChange: vi.fn(),
    followUpQuestions: [],
    onSend: vi.fn(),
    onNewDiagnosis: vi.fn(),
    isSending: false,
    ...overrides,
  };
  return { props, ...render(<QueryClientProvider client={queryClient}><DiagnosticComposer {...props} /></QueryClientProvider>) };
}

describe("DiagnosticComposer", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    vi.spyOn(api, "listDiagnosticSessionAttachments").mockResolvedValue({ items: [], nextCursor: "" });
  });

  it("keeps submission unavailable without a device or question", () => {
    renderComposer({ selectedDevice: undefined, selectedDeviceId: "" });

    expect(screen.getByRole("button", { name: "开始受控诊断" })).toBeDisabled();
    expect(screen.getByText("请先选择或登记设备，以便系统在受控范围内开始诊断。")).toBeInTheDocument();
  });

  it("keeps follow-up and new-session actions as explicit inputs", () => {
    const onQuestionChange = vi.fn();
    const onNewDiagnosis = vi.fn();
    const onSend = vi.fn();
    renderComposer({ sessionId: "session-123456", streamState: "connected", question: "当前问题", followUpQuestions: ["请确认主板版本。"], onQuestionChange, onNewDiagnosis, onSend });

    fireEvent.click(screen.getByRole("button", { name: "请确认主板版本。" }));
    expect(onQuestionChange).toHaveBeenCalledWith("请确认主板版本。");
    fireEvent.click(screen.getByRole("button", { name: "新建诊断" }));
    expect(onNewDiagnosis).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "继续诊断" }));
    expect(onSend).toHaveBeenCalledTimes(1);
    expect(screen.getByText("session-", { exact: false })).toBeInTheDocument();
  });
});
