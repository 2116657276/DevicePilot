import { render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { api, ApiError, type User } from "../../api/client";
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
});
