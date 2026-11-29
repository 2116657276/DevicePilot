import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import App from "./App";
import { api, ApiError, reportUnauthorized, type User } from "./api/client";
import { ResultCard } from "./features/workspace/ResultCard";

const result = {
  schemaVersion: "agent.result.v1" as const,
  summary: "热端温度异常，建议先停止打印并检查传感器连接。",
  evidence: ["温度曲线在打印中断前出现异常。"],
  steps: ["停止打印并等待设备冷却。"],
  risks: ["不要在通电状态拆卸部件。"],
  uncertainty: ["尚未确认传感器插接状态。"],
  shouldEscalate: true,
  handoffReason: "需要人工检查",
  citations: [{ documentId: "doc", revisionId: "rev", title: "Ender-3 V2 指南", section: "温度", sourceUrl: "https://example.com/manual", excerpt: "温度检查", knowledgeLayer: "exact_model" as const }],
};

describe("diagnostic result rendering", () => {
  it("renders summary, risk, handoff and citation without exposing a token", () => {
    render(<ResultCard result={result} />);

    expect(screen.getByTestId("diagnostic-result")).toBeInTheDocument();
    expect(screen.getByText(result.summary)).toBeInTheDocument();
    expect(screen.getByText("建议转人工：需要人工检查")).toBeInTheDocument();
    expect(screen.getByText("不要在通电状态拆卸部件。")).toBeInTheDocument();
    expect(screen.getByText("具体型号")).toBeInTheDocument();
    expect(screen.getByText("打开来源")).toHaveAttribute("href", "https://example.com/manual");
    expect(screen.queryByText("oneTimeConfirmationToken")).not.toBeInTheDocument();
  });
});

describe("application session boundary", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("returns to authentication and clears server state after a protected 401", async () => {
    const user: User = { id: "user-1", email: "customer@example.com", displayName: "Customer", role: "customer" };
    vi.spyOn(api, "login").mockResolvedValue({ user, sessionToken: "session-token", sessionExpiresAt: "2026-08-12T00:00:00Z" });
    vi.spyOn(api, "listDevices").mockImplementation(async () => {
      reportUnauthorized();
      throw new ApiError("expired", { code: "unauthorized", status: 401 });
    });
    vi.spyOn(api, "listWorkOrders").mockResolvedValue({ items: [], nextCursor: "", summary: { total: 0, active: 0, urgent: 0, unassigned: 0 } });

    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <App />
      </QueryClientProvider>,
    );

    fireEvent.change(screen.getByLabelText("邮箱"), { target: { value: user.email } });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "long-enough-password" } });
    fireEvent.click(screen.getByRole("button", { name: /登录并进入工作台/ }));

    await waitFor(() => expect(screen.getByRole("button", { name: /登录并进入工作台/ })).toBeInTheDocument());
    expect(queryClient.getQueryCache().getAll()).toHaveLength(0);
  });
});
