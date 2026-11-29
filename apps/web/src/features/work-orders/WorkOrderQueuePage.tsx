import { useEffect, useMemo, useState } from "react";
import { Alert, Button, Card, Empty, Select, Skeleton, Statistic, Table, Tag, Typography, type TableProps } from "antd";
import { ReloadOutlined } from "@ant-design/icons";
import { useQuery } from "@tanstack/react-query";
import { useSearchParams } from "react-router-dom";
import type { AuthState } from "../../App";
import { api, displayApiError, type WorkOrder, type WorkOrderListOptions, type WorkOrderQueue, type WorkOrderSort } from "../../api/client";
import { CollaborationPanel } from "../../components/CollaborationPanel";

const { Text, Title } = Typography;

const statusLabels: Record<WorkOrder["status"], string> = {
  draft: "草稿",
  submitted: "已提交",
  assigned: "已分派",
  processing: "处理中",
  resolved: "已解决",
  closed: "已关闭",
  cancelled: "已取消",
  rejected: "已拒绝",
  reopened: "已重新打开",
};

type WorkOrderPriority = NonNullable<WorkOrder["priority"]>;

const priorityLabels: Record<WorkOrderPriority, string> = {
  low: "低",
  normal: "普通",
  high: "高",
  urgent: "紧急",
};

const priorityColors: Record<WorkOrderPriority, string> = {
  low: "default",
  normal: "blue",
  high: "gold",
  urgent: "red",
};

const queueLabels: Record<WorkOrderQueue, string> = {
  all: "全部工单",
  mine: "我的工单",
  unassigned: "未分派",
};

const queueOptions: Array<{ value: WorkOrderQueue; label: string }> = [
  { value: "all", label: queueLabels.all },
  { value: "mine", label: queueLabels.mine },
  { value: "unassigned", label: queueLabels.unassigned },
];

function queueOptionsForRole(role: AuthState["user"]["role"]): Array<{ value: WorkOrderQueue; label: string }> {
  return role === "technician" ? queueOptions.filter((value) => value.value !== "unassigned") : queueOptions.filter((value) => value.value !== "mine");
}

const statusOptions = [
  { value: "", label: "全部状态" },
  ...Object.entries(statusLabels).map(([value, label]) => ({ value, label })),
];

const priorityOptions = [
  { value: "", label: "全部优先级" },
  ...Object.entries(priorityLabels).map(([value, label]) => ({ value, label })),
];

const sortOptions: Array<{ value: WorkOrderSort; label: string }> = [
  { value: "recent", label: "最近更新" },
  { value: "priority", label: "优先级优先" },
];

const workOrderStatuses = Object.keys(statusLabels) as WorkOrder["status"][];
const workOrderPriorities = Object.keys(priorityLabels) as WorkOrderPriority[];

function readEnum<T extends string>(value: string | null, values: readonly T[]): T | undefined {
  return value && values.includes(value as T) ? value as T : undefined;
}

function readQueue(value: string | null): WorkOrderQueue {
  return readEnum(value, queueOptions.map((option) => option.value)) ?? "all";
}

function roleCanAccessQueue(role: AuthState["user"]["role"]): boolean {
  return role === "support_agent" || role === "technician" || role === "admin";
}

export function WorkOrderQueuePage({ auth }: { auth: AuthState }) {
  const canAccess = roleCanAccessQueue(auth.user.role);
  const canFilterAssignee = auth.user.role === "support_agent" || auth.user.role === "admin";
  const [searchParams, setSearchParams] = useSearchParams();
  const queue = readQueue(searchParams.get("queue"));
  const status = readEnum(searchParams.get("status"), workOrderStatuses);
  const priority = readEnum(searchParams.get("priority"), workOrderPriorities);
  const sort = readEnum(searchParams.get("sort"), ["recent", "priority"] as const) ?? "recent";
  const assigneeId = canFilterAssignee ? searchParams.get("assignee") || undefined : undefined;
  const [page, setPage] = useState(1);
  const [cursors, setCursors] = useState<Record<number, string | undefined>>({});
  const [selectedOrderId, setSelectedOrderId] = useState("");

  const options = useMemo<WorkOrderListOptions>(() => ({
    queue,
    status,
    priority,
    sort,
    assigneeId,
    cursor: cursors[page],
    pageSize: 10,
  }), [assigneeId, cursors, page, priority, queue, sort, status]);

  const workOrdersQuery = useQuery({
    queryKey: ["work-orders", "queue", options],
    queryFn: () => api.listWorkOrders(auth.token, options),
    enabled: canAccess,
    retry: false,
  });
  const collaboratorsQuery = useQuery({
    queryKey: ["work-order-collaborators"],
    queryFn: () => api.listWorkOrderCollaborators(auth.token),
    enabled: canFilterAssignee,
    retry: false,
  });
  const personalTodoQuery = useQuery({
    queryKey: ["work-orders", "personal-todo", auth.user.id],
    queryFn: () => api.listWorkOrders(auth.token, { queue: "mine", pageSize: 1 }),
    enabled: auth.user.role === "technician",
    retry: false,
  });

  const collaborators = useMemo(() => collaboratorsQuery.data?.items ?? [], [collaboratorsQuery.data]);
  const collaboratorNames = useMemo(() => new Map(collaborators.map((value) => [value.id, value.displayName])), [collaborators]);
  const selectedOrder = useMemo(
    () => workOrdersQuery.data?.items.find((value) => value.id === selectedOrderId),
    [selectedOrderId, workOrdersQuery.data?.items],
  );

  useEffect(() => {
    if (!workOrdersQuery.data) return;
    if (!workOrdersQuery.data.items.some((value) => value.id === selectedOrderId)) {
      setSelectedOrderId(workOrdersQuery.data.items[0]?.id ?? "");
    }
  }, [selectedOrderId, workOrdersQuery.data]);

  function resetPage() {
    setPage(1);
    setCursors({});
    setSelectedOrderId("");
  }

  function updateFilters(next: URLSearchParams) {
    setSearchParams(next, { replace: true });
    resetPage();
  }

  function changeQueue(value: WorkOrderQueue) {
    const next = new URLSearchParams(searchParams);
    if (value === "all") next.delete("queue");
    else next.set("queue", value);
    if (value === "unassigned") {
      next.delete("assignee");
    }
    updateFilters(next);
  }

  function changeStatus(value: string) {
    const next = new URLSearchParams(searchParams);
    if (value) next.set("status", value);
    else next.delete("status");
    updateFilters(next);
  }

  function changePriority(value: string) {
    const next = new URLSearchParams(searchParams);
    if (value) next.set("priority", value);
    else next.delete("priority");
    updateFilters(next);
  }

  function changeSort(value: WorkOrderSort) {
    const next = new URLSearchParams(searchParams);
    if (value === "recent") next.delete("sort");
    else next.set("sort", value);
    updateFilters(next);
  }

  function changeAssignee(value?: string) {
    const next = new URLSearchParams(searchParams);
    if (value) next.set("assignee", value);
    else next.delete("assignee");
    updateFilters(next);
  }

  function clearFilters() {
    setSearchParams({}, { replace: true });
    resetPage();
  }

  function nextPage() {
    const nextCursor = workOrdersQuery.data?.nextCursor;
    if (!nextCursor) return;
    setCursors((current) => ({ ...current, [page + 1]: nextCursor }));
    setPage((current) => current + 1);
    setSelectedOrderId("");
  }

  function previousPage() {
    if (page <= 1) return;
    setPage((current) => current - 1);
    setSelectedOrderId("");
  }

  const columns: TableProps<WorkOrder>["columns"] = [
    {
      title: "工单",
      dataIndex: "number",
      key: "number",
      render: (_value: string, order: WorkOrder) => (
        <Button type="link" className="queue-order-link" onClick={() => setSelectedOrderId(order.id)}>
          {order.number || "草稿工单"}
        </Button>
      ),
    },
    {
      title: "状态",
      dataIndex: "status",
      key: "status",
      render: (value: WorkOrder["status"]) => <Tag>{statusLabels[value]}</Tag>,
    },
    {
      title: "优先级",
      dataIndex: "priority",
      key: "priority",
      render: (value: WorkOrder["priority"]) => {
        const normalized = value ?? "normal";
        return <Tag color={priorityColors[normalized]}>{priorityLabels[normalized]}</Tag>;
      },
    },
    {
      title: "负责人",
      dataIndex: "assignedTechnicianId",
      key: "assignee",
      render: (value: string | null) => value ? collaboratorNames.get(value) ?? `工程师 ${value.slice(0, 8)}` : <Text type="secondary">未分派</Text>,
    },
    {
      title: "更新时间",
      dataIndex: "updatedAt",
      key: "updatedAt",
      render: (value: string) => new Date(value).toLocaleString(),
    },
  ];

  if (!canAccess) {
    return <Alert type="warning" showIcon title="客服队列仅对客服、工程师和管理员开放" description="客户请从诊断工作台查看自己的工单。" />;
  }

  return (
    <section className="work-order-queue-page" aria-label="客服工单队列">
      <section className="queue-intro">
        <div>
          <Text className="header-eyebrow">WORK ORDER OPERATIONS</Text>
          <Title level={1}>客服工单队列</Title>
          <Text type="secondary">用稳定游标浏览当前可见工单，再在详情面板中完成分派、状态流转、协作和维修记录。</Text>
        </div>
        <Button icon={<ReloadOutlined />} onClick={() => void workOrdersQuery.refetch()} loading={workOrdersQuery.isFetching}>刷新队列</Button>
      </section>

      <Card className="queue-card" variant="borderless">
        <div className="queue-summary" aria-label="队列摘要" aria-busy={workOrdersQuery.isLoading}>
          {workOrdersQuery.isLoading ? Array.from({ length: 4 }, (_value, index) => <Skeleton.Input key={index} active block size="small" />) : <>
            <Statistic title="匹配工单" value={workOrdersQuery.data?.summary.total ?? 0} />
            <Statistic title="活跃工单" value={workOrdersQuery.data?.summary.active ?? 0} styles={{ content: { color: "#1c6a62" } }} />
            <Statistic title="紧急" value={workOrdersQuery.data?.summary.urgent ?? 0} styles={{ content: { color: "#b7474a" } }} />
            <Statistic title="未分派" value={workOrdersQuery.data?.summary.unassigned ?? 0} styles={{ content: { color: "#b96d1b" } }} />
          </>}
        </div>
        <div className="queue-toolbar" aria-label="工单筛选">
          <Select aria-label="队列范围" value={queue} options={queueOptionsForRole(auth.user.role)} onChange={changeQueue} />
          <Select aria-label="状态筛选" value={status ?? ""} options={statusOptions} onChange={changeStatus} />
          <Select aria-label="优先级筛选" value={priority ?? ""} options={priorityOptions} onChange={changePriority} />
          <Select aria-label="排序方式" value={sort} options={sortOptions} onChange={changeSort} />
          {canFilterAssignee && <Select aria-label="负责人筛选" allowClear placeholder="负责人" value={assigneeId} loading={collaboratorsQuery.isLoading} disabled={queue === "unassigned" || Boolean(collaboratorsQuery.error)} onChange={changeAssignee} options={collaborators.filter((value) => value.role === "technician").map((value) => ({ value: value.id, label: value.displayName }))} />}
          <Button onClick={clearFilters}>清除筛选</Button>
        </div>
        {auth.user.role !== "technician" && (workOrdersQuery.data?.summary.unassigned ?? 0) > 0 && queue !== "unassigned" && <Alert className="queue-inline-alert" type="warning" showIcon title={`${workOrdersQuery.data?.summary.unassigned ?? 0} 条工单尚未分派`} action={<Button size="small" onClick={() => changeQueue("unassigned")}>查看未分派</Button>} />}
        {auth.user.role === "technician" && <Alert className="queue-inline-alert" type="info" showIcon title="个人待办" description={personalTodoQuery.isLoading ? "正在读取我的工单" : `当前有 ${personalTodoQuery.data?.summary.active ?? 0} 条活跃工单待处理`} action={<Button size="small" onClick={() => changeQueue("mine")}>打开我的工单</Button>} />}
        {collaboratorsQuery.error && <Alert className="queue-inline-alert" type="warning" showIcon title="负责人列表暂时不可用" description={displayApiError(collaboratorsQuery.error)} action={<Button size="small" onClick={() => void collaboratorsQuery.refetch()}>重试负责人列表</Button>} />}
        {workOrdersQuery.error && !workOrdersQuery.data ? (
          <Alert type="error" showIcon title="工单队列暂时不可用" description={displayApiError(workOrdersQuery.error)} action={<Button size="small" onClick={() => void workOrdersQuery.refetch()}>重试队列</Button>} />
        ) : workOrdersQuery.isLoading ? (
          <div className="queue-loading" aria-busy="true" aria-label="正在读取工单队列"><Skeleton active title={{ width: "24%" }} paragraph={{ rows: 6, width: ["100%", "94%", "100%", "84%", "100%", "72%"] }} /></div>
        ) : workOrdersQuery.data?.items.length ? (
          <>
            <Table<WorkOrder> className="queue-table" rowKey="id" columns={columns} dataSource={workOrdersQuery.data.items} loading={workOrdersQuery.isFetching} pagination={false} rowClassName={(value) => value.id === selectedOrderId ? "queue-row-selected" : ""} />
            <div className="queue-pagination">
              <Button aria-label="上一页工单" disabled={page <= 1 || workOrdersQuery.isFetching} onClick={previousPage}>上一页</Button>
              <Text type="secondary">第 {page} 页</Text>
              <Button aria-label="下一页工单" disabled={!workOrdersQuery.data.nextCursor || workOrdersQuery.isFetching} onClick={nextPage}>下一页</Button>
            </div>
          </>
        ) : (
          <Empty description="当前筛选下暂无工单"><Button onClick={clearFilters}>清除筛选</Button></Empty>
        )}
      </Card>

      <Card className="queue-detail-card" variant="borderless" title={selectedOrder ? `处理 ${selectedOrder.number || "草稿工单"}` : "工单详情"}>
        {workOrdersQuery.isLoading ? <Skeleton active title={{ width: "34%" }} paragraph={{ rows: 5 }} /> : selectedOrder ? <CollaborationPanel token={auth.token} user={auth.user} order={selectedOrder} /> : <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="选择一条工单查看协作详情" />}
      </Card>
    </section>
  );
}
