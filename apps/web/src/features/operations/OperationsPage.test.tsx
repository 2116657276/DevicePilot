import { render, screen } from "@testing-library/react";
import { App as AntApp } from "antd";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { api, ApiError, type User } from "../../api/client";
import { OperationsPage } from "./OperationsPage";

const admin: User = {
  id: "00000000-0000-0000-0000-000000000001",
  email: "admin@example.com",
  displayName: "Admin",
  role: "admin",
};

function renderOperations() {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <AntApp>
        <MemoryRouter>
          <OperationsPage auth={{ token: "session-token", user: admin }} />
        </MemoryRouter>
      </AntApp>
    </QueryClientProvider>,
  );
}

describe("OperationsPage", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("keeps source governance actionable when the source list fails", async () => {
    vi.spyOn(api, "getQualityOverview").mockRejectedValue(new ApiError("质量服务不可用", { code: "dependency_unavailable", status: 503 }));
    vi.spyOn(api, "listKnowledgeSources").mockRejectedValue(new ApiError("资料服务不可用", { code: "dependency_unavailable", status: 503 }));

    renderOperations();

    expect(await screen.findByText("资料列表暂时不可用")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试资料列表" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重新读取本机报告" })).toBeInTheDocument();
  });
});
