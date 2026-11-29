import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter, useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { api, type User, type WorkOrder } from "../../api/client";
import { WorkOrderQueuePage } from "./WorkOrderQueuePage";

const support: User = {
  id: "00000000-0000-0000-0000-000000000002",
  email: "support@example.com",
  displayName: "Support",
  role: "support_agent",
};

const order: WorkOrder = {
  id: "00000000-0000-0000-0000-000000000010",
  number: "WO-0001",
  deviceId: "00000000-0000-0000-0000-000000000011",
  status: "submitted",
  description: "温度异常",
  priority: "urgent",
  assignedTechnicianId: null,
  createdAt: "2026-08-05T00:00:00Z",
  updatedAt: "2026-08-05T00:00:00Z",
};

function LocationProbe() {
  const location = useLocation();
  return <output data-testid="queue-location">{location.search}</output>;
}

function renderQueue(user = support) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/work-orders"]}>
        <WorkOrderQueuePage auth={{ token: "session-token", user }} />
        <LocationProbe />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

describe("WorkOrderQueuePage", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    vi.spyOn(api, "listWorkOrderCollaborators").mockResolvedValue({ items: [{ id: "00000000-0000-0000-0000-000000000012", displayName: "工程师 A", role: "technician" }] });
    vi.spyOn(api, "listWorkOrderComments").mockResolvedValue([]);
    vi.spyOn(api, "getWorkOrderRepairResult").mockRejectedValue(new Error("not needed"));
  });

  it("renders the filtered summary, queue row and selected work-order details", async () => {
    const listWorkOrders = vi.spyOn(api, "listWorkOrders").mockResolvedValue({
      items: [order],
      nextCursor: "",
      summary: { total: 1, active: 1, urgent: 1, unassigned: 1 },
    });

    renderQueue();

    expect(await screen.findByText("客服工单队列")).toBeInTheDocument();
    expect(await screen.findByText("匹配工单")).toBeInTheDocument();
    expect(await screen.findByText("WO-0001")).toBeInTheDocument();
    expect(screen.getAllByText("未分派").length).toBeGreaterThanOrEqual(2);
    expect(await screen.findByText("协作与维修记录")).toBeInTheDocument();
    expect(listWorkOrders).toHaveBeenCalledWith("session-token", expect.objectContaining({ queue: "all", pageSize: 10 }));
  });

  it("shows a retry action when the queue request fails", async () => {
    const listWorkOrders = vi.spyOn(api, "listWorkOrders")
      .mockRejectedValueOnce(new Error("queue unavailable"))
      .mockResolvedValueOnce({ items: [], nextCursor: "", summary: { total: 0, active: 0, urgent: 0, unassigned: 0 } });

    renderQueue();

    expect(await screen.findByText("工单队列暂时不可用")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "重试队列" }));
    await waitFor(() => expect(listWorkOrders).toHaveBeenCalledTimes(2));
    expect(await screen.findByText("当前筛选下暂无工单")).toBeInTheDocument();
  });

  it("changes the server-side queue scope without changing the cursor contract", async () => {
    const technician: User = { ...support, id: "00000000-0000-0000-0000-000000000003", role: "technician" };
    const listWorkOrders = vi.spyOn(api, "listWorkOrders").mockResolvedValue({
      items: [],
      nextCursor: "",
      summary: { total: 0, active: 0, urgent: 0, unassigned: 0 },
    });

    renderQueue(technician);
    const scope = await screen.findByRole("combobox", { name: "队列范围" });
    fireEvent.mouseDown(scope);
    fireEvent.click(await screen.findByText("我的工单"));

    await waitFor(() => expect(listWorkOrders).toHaveBeenLastCalledWith("session-token", expect.objectContaining({ queue: "mine", cursor: undefined, pageSize: 10 })));
    expect(screen.getByTestId("queue-location")).toHaveTextContent("?queue=mine");
  });
});
