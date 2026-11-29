import { render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { api } from "../../api/client";
import { TaskOperationsPanel } from "./TaskOperationsPanel";

function renderPanel() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(<QueryClientProvider client={queryClient}><TaskOperationsPanel token="admin-session" /></QueryClientProvider>);
}

describe("TaskOperationsPanel", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("shows low-sensitivity task state and retries a retryable task", async () => {
    vi.spyOn(api, "listAdminTasks").mockResolvedValue({ items: [{ id: 9, kind: "diagnostic_attachment_process", state: "retryable", attempt: 2, maxAttempts: 5, createdAt: "2026-08-24T00:00:00Z", scheduledAt: null, attemptedAt: null, finalizedAt: null, errorClass: "object_read_failed", retryable: true }], nextCursor: "" });
    const retry = vi.spyOn(api, "retryAdminTask").mockResolvedValue({ id: 9, kind: "diagnostic_attachment_process", state: "available", attempt: 3, maxAttempts: 5, createdAt: "2026-08-24T00:00:00Z", scheduledAt: null, attemptedAt: null, finalizedAt: null, errorClass: null, retryable: false });

    renderPanel();

    expect(await screen.findByText("诊断附件校验")).toBeInTheDocument();
    expect(screen.getByText("可重试")).toBeInTheDocument();
    expect(screen.queryByText("object_read_failed")).toBeInTheDocument();
    screen.getByRole("button", { name: "重试" }).click();
    await waitFor(() => expect(retry).toHaveBeenCalledWith("admin-session", 9, expect.any(String)));
  });
});
