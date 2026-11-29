import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "../../api/client";
import { DiagnosticAttachmentPanel } from "./DiagnosticAttachmentPanel";

function renderPanel(sessionId = "session-1", selectedIds: string[] = [], onSelectionChange = vi.fn()) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return { onSelectionChange, ...render(<QueryClientProvider client={queryClient}><DiagnosticAttachmentPanel token="session-token" sessionId={sessionId} selectedIds={selectedIds} onSelectionChange={onSelectionChange} /></QueryClientProvider>) };
}

describe("DiagnosticAttachmentPanel", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("keeps upload unavailable until a diagnostic session exists", () => {
    renderPanel("");
    expect(screen.getByText("先提交一条问题创建诊断会话")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "上传文本附件" })).not.toBeInTheDocument();
  });

  it("lists controlled states, selects ready evidence and uploads through the API", async () => {
    vi.spyOn(api, "listDiagnosticSessionAttachments").mockResolvedValue({ items: [
      { id: "attachment-ready", sessionId: "session-1", workOrderId: null, fileName: "printer.cfg", mediaType: "text/x-config", sizeBytes: 20, sha256: "a".repeat(64), status: "ready", taskId: 1, failureReason: null, createdAt: "2026-08-24T00:00:00Z", updatedAt: "2026-08-24T00:00:00Z", processedAt: "2026-08-24T00:00:01Z" },
      { id: "attachment-processing", sessionId: "session-1", workOrderId: null, fileName: "debug.log", mediaType: "text/x-log", sizeBytes: 40, sha256: "b".repeat(64), status: "processing", taskId: 2, failureReason: null, createdAt: "2026-08-24T00:00:00Z", updatedAt: "2026-08-24T00:00:00Z", processedAt: null },
    ], nextCursor: "" });
    const upload = vi.spyOn(api, "uploadDiagnosticSessionAttachment").mockResolvedValue({ id: "attachment-new", sessionId: "session-1", workOrderId: null, fileName: "new.txt", mediaType: "text/plain", sizeBytes: 4, sha256: "c".repeat(64), status: "uploaded", taskId: 3, failureReason: null, createdAt: "2026-08-24T00:00:00Z", updatedAt: "2026-08-24T00:00:00Z", processedAt: null });
    const { onSelectionChange, container } = renderPanel();

    expect(await screen.findByText("printer.cfg")).toBeInTheDocument();
    expect(screen.getByText("校验中")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("checkbox", { name: "引用 printer.cfg" }));
    expect(onSelectionChange).toHaveBeenCalledWith(["attachment-ready"]);

    const file = new File(["mode"], "new.txt", { type: "text/plain" });
    const input = container.querySelector('input[type="file"]');
    expect(input).not.toBeNull();
    fireEvent.change(input as HTMLInputElement, { target: { files: [file] } });
    await waitFor(() => expect(upload).toHaveBeenCalledWith("session-token", "session-1", file, expect.any(String)));
  });
});
