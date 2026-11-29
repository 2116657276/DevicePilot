import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { api, ApiError, type User, type WorkOrder } from "../api/client";
import { CollaborationPanel } from "./CollaborationPanel";

const customer: User = {
  id: "00000000-0000-0000-0000-000000000001",
  email: "customer@example.com",
  displayName: "Customer",
  role: "customer",
};

const support: User = {
  id: "00000000-0000-0000-0000-000000000002",
  email: "support@example.com",
  displayName: "Support",
  role: "support_agent",
};

const technician: User = {
  id: "00000000-0000-0000-0000-000000000003",
  email: "technician@example.com",
  displayName: "Technician",
  role: "technician",
};

const order: WorkOrder = {
  id: "00000000-0000-0000-0000-000000000010",
  number: "WO-0001",
  deviceId: "00000000-0000-0000-0000-000000000011",
  status: "submitted",
  description: "温度异常",
  priority: "high",
  assignedTechnicianId: null,
  createdAt: "2026-08-05T00:00:00Z",
  updatedAt: "2026-08-05T00:00:00Z",
};

function renderPanel(user: User, value: WorkOrder = order) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <CollaborationPanel token="session-token" user={user} order={value} />
    </QueryClientProvider>,
  );
}

describe("CollaborationPanel", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    vi.spyOn(api, "listWorkOrderComments").mockResolvedValue([]);
    vi.spyOn(api, "listWorkOrderCollaborators").mockResolvedValue({ items: [] });
  });

  it("keeps the customer view limited to customer comments and supports adding one", async () => {
    vi.mocked(api.listWorkOrderComments).mockResolvedValue([
      {
        id: "comment-1",
        workOrderId: order.id,
        actorId: customer.id,
        visibility: "customer",
        body: "设备仍然无法运行",
        createdAt: "2026-08-05T00:00:00Z",
      },
    ]);
    const createComment = vi.spyOn(api, "createWorkOrderComment").mockResolvedValue({
      id: "comment-2",
      workOrderId: order.id,
      actorId: customer.id,
      visibility: "customer",
      body: "补充线束信息",
      createdAt: "2026-08-05T00:01:00Z",
    });

    renderPanel(customer);

    expect(await screen.findByText("设备仍然无法运行")).toBeInTheDocument();
    expect(screen.queryByText("内部")).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("客户评论"), { target: { value: "补充线束信息" } });
    fireEvent.click(screen.getByRole("button", { name: "添加评论" }));

    await waitFor(() => expect(createComment).toHaveBeenCalledWith("session-token", order.id, "customer", "补充线束信息", expect.any(String)));
  });

  it("keeps comment failures distinct from an empty comment list and supports retry", async () => {
    vi.mocked(api.listWorkOrderComments)
      .mockRejectedValueOnce(new ApiError("comments unavailable", { code: "dependency_unavailable", status: 503 }))
      .mockResolvedValueOnce([
        {
          id: "comment-recovered",
          workOrderId: order.id,
          actorId: customer.id,
          visibility: "customer",
          body: "恢复后的评论",
          createdAt: "2026-08-05T00:02:00Z",
        },
      ]);

    renderPanel(customer);

    expect(await screen.findByText("评论暂时不可用")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "重试评论" }));
    expect(await screen.findByText("恢复后的评论")).toBeInTheDocument();
  });

  it("reuses a parent event feed without opening a second work-order subscription", async () => {
    const listEvents = vi.spyOn(api, "listWorkOrderEvents");
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <CollaborationPanel token="session-token" user={customer} order={order} eventFeed={{ events: [], streamState: "connected" }} />
      </QueryClientProvider>,
    );

    expect(await screen.findByText("实时连接")).toBeInTheDocument();
    expect(listEvents).not.toHaveBeenCalled();
  });

  it("shows staff-only collaboration controls and saves a repair result", async () => {
    vi.mocked(api.listWorkOrderComments).mockResolvedValue([
      {
        id: "comment-1",
        workOrderId: order.id,
        actorId: customer.id,
        visibility: "customer",
        body: "客户可见信息",
        createdAt: "2026-08-05T00:00:00Z",
      },
      {
        id: "comment-2",
        workOrderId: order.id,
        actorId: support.id,
        visibility: "internal",
        body: "内部备注",
        createdAt: "2026-08-05T00:01:00Z",
      },
    ]);
    vi.mocked(api.listWorkOrderCollaborators).mockResolvedValue({
      items: [{ id: "00000000-0000-0000-0000-000000000012", displayName: "Technician", role: "technician" }],
    });
    vi.spyOn(api, "getWorkOrderRepairResult").mockResolvedValue({
      workOrderId: order.id,
      actualFault: "",
      resolution: "",
      verification: "",
      partsUsed: "",
      recordedBy: support.id,
      recordedAt: "2026-08-05T00:01:00Z",
      updatedAt: "2026-08-05T00:01:00Z",
    });
    const saveRepair = vi.spyOn(api, "saveWorkOrderRepairResult").mockResolvedValue({
      workOrderId: order.id,
      actualFault: "热敏电阻接触不良",
      resolution: "重新固定连接线",
      verification: "连续打印稳定",
      partsUsed: "连接线",
      recordedBy: support.id,
      recordedAt: "2026-08-05T00:02:00Z",
      updatedAt: "2026-08-05T00:02:00Z",
    });

    renderPanel(support, { ...order, status: "processing" });

    expect(await screen.findByText("内部备注")).toBeInTheDocument();
    expect(screen.getByText("协作账号")).toBeInTheDocument();
    expect(await screen.findByText(/最近记录/)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("实际故障"), { target: { value: "热敏电阻接触不良" } });
    fireEvent.change(screen.getByLabelText("处理方案"), { target: { value: "重新固定连接线" } });
    fireEvent.change(screen.getByLabelText("验证结果"), { target: { value: "连续打印稳定" } });
    fireEvent.click(screen.getByRole("button", { name: "保存维修结果" }));

    await waitFor(() =>
      expect(saveRepair).toHaveBeenCalledWith("session-token", order.id, {
        actualFault: "热敏电阻接触不良",
        resolution: "重新固定连接线",
        verification: "连续打印稳定",
        partsUsed: "",
      }, expect.any(String)),
    );
  });

  it("lets support staff advance the work-order state", async () => {
    const transition = vi.spyOn(api, "transitionWorkOrder").mockResolvedValue({ ...order, status: "assigned" });

    renderPanel(support);

    fireEvent.click(await screen.findByRole("button", { name: "标记已分派" }));

    await waitFor(() => expect(transition).toHaveBeenCalledWith("session-token", order.id, "assigned", "", expect.any(String)));
  });

  it("only exposes cancellation to a customer", async () => {
    renderPanel(customer);

    expect(await screen.findByRole("button", { name: "取消工单" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "标记已分派" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "拒绝工单" })).not.toBeInTheDocument();
  });

  it("lets the assigned technician start processing without exposing staff reassignment controls", async () => {
    const transition = vi.spyOn(api, "transitionWorkOrder").mockResolvedValue({ ...order, status: "processing" });
    const assigned = { ...order, status: "assigned" as const, assignedTechnicianId: technician.id };

    renderPanel(technician, assigned);

    fireEvent.click(await screen.findByRole("button", { name: "开始处理" }));

    await waitFor(() => expect(transition).toHaveBeenCalledWith("session-token", assigned.id, "processing", "", expect.any(String)));
    expect(screen.queryByRole("button", { name: "分派工程师" })).not.toBeInTheDocument();
  });

  it("resets local fields and hydrates the selected work order repair result", async () => {
    const nextOrder = { ...order, id: "00000000-0000-0000-0000-000000000013", status: "processing" as const };
    vi.spyOn(api, "getWorkOrderRepairResult").mockImplementation(async (_token, workOrderId) => ({
      workOrderId,
      actualFault: workOrderId === order.id ? "旧故障" : "新故障",
      resolution: workOrderId === order.id ? "旧处理" : "新处理",
      verification: workOrderId === order.id ? "旧验证" : "新验证",
      partsUsed: workOrderId === order.id ? "旧部件" : "新部件",
      recordedBy: support.id,
      recordedAt: "2026-08-05T00:01:00Z",
      updatedAt: workOrderId === order.id ? "2026-08-05T00:01:00Z" : "2026-08-05T00:02:00Z",
    }));
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const view = render(
      <QueryClientProvider client={queryClient}>
        <CollaborationPanel token="session-token" user={support} order={{ ...order, status: "processing" }} />
      </QueryClientProvider>,
    );

    expect(await screen.findByDisplayValue("旧故障")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("实际故障"), { target: { value: "编辑中的故障" } });
    view.rerender(
      <QueryClientProvider client={queryClient}>
        <CollaborationPanel token="session-token" user={support} order={nextOrder} />
      </QueryClientProvider>,
    );

    expect(await screen.findByDisplayValue("新故障")).toBeInTheDocument();
    expect(screen.queryByDisplayValue("编辑中的故障")).not.toBeInTheDocument();
  });
});
