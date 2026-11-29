import { useEffect, useMemo, useRef, useState } from "react";
import { Alert, Button, Card, Empty, Input, Modal, Select, Skeleton, Space, Tag, Timeline, Typography } from "antd";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api, ApiError, displayApiError, newIdempotencyKey, type User, type WorkOrder, type WorkOrderEvent } from "../api/client";
import { useWorkOrderEvents, type WorkOrderStreamState } from "../features/workspace/useWorkOrderEvents";

const { Text } = Typography;

type CollaborationPanelProps = {
  token: string;
  user: User;
  order: WorkOrder;
  eventFeed?: { events: WorkOrderEvent[]; streamState: WorkOrderStreamState };
};

function statusLabel(status: WorkOrder["status"]): string {
  const labels: Record<WorkOrder["status"], string> = {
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
  return labels[status];
}

const allowedTransitions: Record<WorkOrder["status"], WorkOrder["status"][]> = {
  draft: ["submitted", "cancelled"],
  submitted: ["assigned", "rejected", "cancelled"],
  assigned: ["processing", "cancelled"],
  processing: ["resolved", "cancelled"],
  resolved: ["closed", "reopened"],
  closed: ["reopened"],
  cancelled: [],
  rejected: [],
  reopened: ["assigned", "processing", "cancelled"],
};

const transitionLabel: Record<WorkOrder["status"], string> = {
  draft: "草稿",
  submitted: "提交工单",
  assigned: "标记已分派",
  processing: "开始处理",
  resolved: "标记已解决",
  closed: "关闭工单",
  cancelled: "取消工单",
  rejected: "拒绝工单",
  reopened: "重新打开",
};

function nextStatuses(order: WorkOrder, user: User): WorkOrder["status"][] {
  const values = allowedTransitions[order.status];
  if (user.role === "support_agent" || user.role === "admin") {
    return values;
  }
  if (user.role === "technician") {
    return order.assignedTechnicianId === user.id ? values.filter((value) => value !== "cancelled") : [];
  }
  return values.filter((value) => value === "cancelled");
}

function requiresTransitionConfirmation(status: WorkOrder["status"]): boolean {
  return status === "cancelled" || status === "rejected" || status === "closed";
}

function eventLabel(type: string): string {
  const labels: Record<string, string> = {
    work_order_created: "工单已创建",
    work_order_assigned: "已分派工程师",
    work_order_status_changed: "状态已更新",
    work_order_comment_added: "新增协作记录",
    work_order_repair_result_recorded: "已记录维修结果",
  };
  return labels[type] ?? "工单发生更新";
}

export function CollaborationPanel({ token, user, order, eventFeed }: CollaborationPanelProps) {
  const queryClient = useQueryClient();
  const isStaff = user.role !== "customer";
  const canAssign = user.role === "support_agent" || user.role === "admin";
  const [comment, setComment] = useState("");
  const [visibility, setVisibility] = useState<"customer" | "internal">("customer");
  const [technicianId, setTechnicianId] = useState(order.assignedTechnicianId ?? "");
  const [actualFault, setActualFault] = useState("");
  const [resolution, setResolution] = useState("");
  const [verification, setVerification] = useState("");
  const [partsUsed, setPartsUsed] = useState("");
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [pendingTransition, setPendingTransition] = useState<WorkOrder["status"]>();
  const pendingActionKeys = useRef(new Map<string, string>());
  const localEventFeed = useWorkOrderEvents(token, eventFeed ? undefined : order.id);
  const { events, streamState } = eventFeed ?? localEventFeed;

  const commentsQuery = useQuery({
    queryKey: ["work-order-comments", order.id],
    queryFn: () => api.listWorkOrderComments(token, order.id),
  });
  const collaboratorsQuery = useQuery({
    queryKey: ["work-order-collaborators"],
    queryFn: () => api.listWorkOrderCollaborators(token),
    enabled: canAssign,
  });
  const repairQuery = useQuery({
    queryKey: ["work-order-repair-result", order.id],
    queryFn: () => api.getWorkOrderRepairResult(token, order.id),
    enabled: isStaff && ["processing", "resolved", "closed"].includes(order.status),
    retry: false,
  });

  const technicians = useMemo(
    () => (collaboratorsQuery.data?.items ?? []).filter((value) => value.role === "technician"),
    [collaboratorsQuery.data],
  );
  const repairResultMissing = repairQuery.error instanceof ApiError && repairQuery.error.code === "not_found";

  async function run(action: string, intent: string, operation: (key: string) => Promise<unknown>) {
    setBusy(action);
    setError("");
    const key = pendingActionKeys.current.get(intent) ?? newIdempotencyKey();
    pendingActionKeys.current.set(intent, key);
    try {
      await operation(key);
      pendingActionKeys.current.delete(intent);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["work-orders"] }),
        queryClient.invalidateQueries({ queryKey: ["work-order-events", order.id] }),
        queryClient.invalidateQueries({ queryKey: ["work-order-comments", order.id] }),
        queryClient.invalidateQueries({ queryKey: ["work-order-repair-result", order.id] }),
      ]);
      if (action === "comment") setComment("");
    } catch (operationError) {
      setError(displayApiError(operationError));
    } finally {
      setBusy("");
    }
  }

  const canRecordRepair = isStaff && ["processing", "resolved"].includes(order.status);
  const transitions = useMemo(() => nextStatuses(order, user), [order, user]);

  useEffect(() => {
    setComment("");
    setVisibility("customer");
    setTechnicianId(order.assignedTechnicianId ?? "");
    setActualFault("");
    setResolution("");
    setVerification("");
    setPartsUsed("");
    setPendingTransition(undefined);
  }, [order.assignedTechnicianId, order.id]);

  useEffect(() => {
    if (!repairQuery.data || repairQuery.data.workOrderId !== order.id) return;
    setActualFault(repairQuery.data.actualFault);
    setResolution(repairQuery.data.resolution);
    setVerification(repairQuery.data.verification);
    setPartsUsed(repairQuery.data.partsUsed ?? "");
  }, [order.id, repairQuery.data]);

  async function transition(status: WorkOrder["status"]) {
    setPendingTransition(undefined);
    await run(`transition:${status}`, `transition:${order.id}:${status}`, (key) => api.transitionWorkOrder(token, order.id, status, "", key));
  }

  function requestTransition(status: WorkOrder["status"]) {
    if (requiresTransitionConfirmation(status)) {
      setPendingTransition(status);
      return;
    }
    void transition(status);
  }

  return (
    <Card title="协作与维修记录" className="card-gap" data-testid="collaboration-panel">
      <Space orientation="vertical" size="middle" className="full-width">
        <Space wrap>
          <Tag color={isStaff ? "blue" : "green"}>{isStaff ? "协作账号" : "客户视图"}</Tag>
          <Text type="secondary">当前状态：{statusLabel(order.status)}</Text>
          {order.assignedTechnicianId && <Text type="secondary">已有关联工程师</Text>}
        </Space>

        {transitions.length > 0 && (
          <div className="status-actions" aria-label="工单状态操作">
            <Text strong>状态操作</Text>
            <Space wrap>
              {transitions.map((status) => (
                <Button
                  key={status}
                  type={status === "cancelled" || status === "rejected" ? "default" : "primary"}
                  danger={status === "cancelled" || status === "rejected"}
                  loading={busy === `transition:${status}`}
                  onClick={() => requestTransition(status)}
                >
                  {transitionLabel[status]}
                </Button>
              ))}
            </Space>
            <Text type="secondary">状态变更会写入事件和审计记录，并刷新当前工单。</Text>
          </div>
        )}

        {error && <Alert showIcon type="error" title={error} />}

        <div className="work-order-timeline" aria-label="工单处理时间线">
          <Space align="center" size="small"><Text strong>处理时间线</Text><Tag color={streamState === "connected" ? "green" : streamState === "fallback" ? "gold" : "default"}>{streamState === "connected" ? "实时连接" : streamState === "fallback" ? "轮询补偿" : "等待事件"}</Tag></Space>
          {events.length > 0 ? <Timeline items={events.slice(-8).reverse().map((event) => ({ key: String(event.sequence), children: <Space orientation="vertical" size={0}><Text>{eventLabel(event.type)}</Text><Text type="secondary">{new Date(event.createdAt).toLocaleString()}</Text></Space> }))} /> : <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无处理事件" />}
        </div>

        {canAssign && (
          <Space wrap>
            {collaboratorsQuery.error && <Alert type="error" showIcon title="工程师列表暂时不可用" action={<Button size="small" onClick={() => void collaboratorsQuery.refetch()}>重试工程师列表</Button>} />}
            <Select
              aria-label="选择工程师"
              placeholder="选择工程师"
              value={technicianId || undefined}
              onChange={setTechnicianId}
              loading={collaboratorsQuery.isLoading}
              disabled={Boolean(collaboratorsQuery.error)}
              options={technicians.map((value) => ({ value: value.id, label: value.displayName }))}
              style={{ minWidth: 220 }}
            />
            <Button
              type="primary"
              disabled={Boolean(collaboratorsQuery.error) || !technicianId || !["submitted", "assigned", "reopened"].includes(order.status)}
              loading={busy === "assign"}
              onClick={() => void run("assign", `assign:${order.id}:${technicianId}`, (key) => api.assignWorkOrderTechnician(token, order.id, technicianId, key))}
            >
              分派工程师
            </Button>
          </Space>
        )}

        <div>
          <Text strong>评论与备注</Text>
          {commentsQuery.isLoading ? <Skeleton active title={{ width: "32%" }} paragraph={{ rows: 3, width: ["100%", "88%", "72%"] }} /> : commentsQuery.error ? <Alert type="error" showIcon title="评论暂时不可用" description={displayApiError(commentsQuery.error)} action={<Button size="small" onClick={() => void commentsQuery.refetch()}>重试评论</Button>} /> : commentsQuery.data && commentsQuery.data.length > 0 ? (
            <ul className="collaboration-comment-list">
              {commentsQuery.data.map((value) => (
                <li key={value.id}>
                  <Space orientation="vertical" size={0}>
                    <Space size="small">
                      <Tag color={value.visibility === "internal" ? "orange" : "green"}>{value.visibility === "internal" ? "内部" : "客户可见"}</Tag>
                      <Text type="secondary">{new Date(value.createdAt).toLocaleString()}</Text>
                    </Space>
                    <Text>{value.body}</Text>
                  </Space>
                </li>
              ))}
            </ul>
          ) : <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无评论或备注" />}
        </div>

        <Input.TextArea
          aria-label={isStaff && visibility === "internal" ? "内部备注" : "客户评论"}
          rows={3}
          maxLength={4000}
          showCount
          placeholder={isStaff && visibility === "internal" ? "仅协作人员可见的处理备注" : "向客服或工程师补充信息"}
          value={comment}
          onChange={(event) => setComment(event.target.value)}
        />
        <Space wrap>
          {isStaff && (
            <Select
              aria-label="评论可见范围"
              value={visibility}
              onChange={setVisibility}
              options={[{ value: "customer", label: "客户可见" }, { value: "internal", label: "内部备注" }]}
              style={{ minWidth: 130 }}
            />
          )}
          <Button
            type="primary"
            disabled={!comment.trim()}
            loading={busy === "comment"}
            onClick={() => void run("comment", `comment:${order.id}:${visibility}:${comment.trim()}`, (key) => api.createWorkOrderComment(token, order.id, visibility, comment.trim(), key))}
          >
            添加{isStaff && visibility === "internal" ? "内部备注" : "评论"}
          </Button>
        </Space>

        {canRecordRepair && (
          <div className="collaboration-repair-form">
            <Text strong>维修结果</Text>
            {repairQuery.isLoading ? <Skeleton active title={{ width: "30%" }} paragraph={{ rows: 4 }} /> : <>
              {repairQuery.error && !repairResultMissing && <Alert type="error" showIcon title="维修记录暂时不可用" description={displayApiError(repairQuery.error)} action={<Button size="small" onClick={() => void repairQuery.refetch()}>重试维修记录</Button>} />}
              {repairQuery.data && <Alert type="info" showIcon title={`最近记录：${new Date(repairQuery.data.updatedAt).toLocaleString()}`} />}
              <Input aria-label="实际故障" placeholder="实际故障" value={actualFault} onChange={(event) => setActualFault(event.target.value)} />
              <Input.TextArea aria-label="处理方案" placeholder="处理方案" rows={2} value={resolution} onChange={(event) => setResolution(event.target.value)} />
              <Input.TextArea aria-label="验证结果" placeholder="验证结果" rows={2} value={verification} onChange={(event) => setVerification(event.target.value)} />
              <Input aria-label="使用部件" placeholder="使用部件（可选）" value={partsUsed} onChange={(event) => setPartsUsed(event.target.value)} />
              <Button
                type="primary"
                disabled={!actualFault.trim() || !resolution.trim() || !verification.trim()}
                loading={busy === "repair"}
                onClick={() => {
                  const body = { actualFault: actualFault.trim(), resolution: resolution.trim(), verification: verification.trim(), partsUsed: partsUsed.trim() };
                  void run("repair", `repair:${order.id}:${JSON.stringify(body)}`, (key) => api.saveWorkOrderRepairResult(token, order.id, body, key));
                }}
              >
                保存维修结果
              </Button>
            </>}
          </div>
        )}
      </Space>
      <Modal
        title={`确认${pendingTransition ? transitionLabel[pendingTransition] : "状态变更"}`}
        open={Boolean(pendingTransition)}
        onCancel={() => setPendingTransition(undefined)}
        onOk={() => pendingTransition && void transition(pendingTransition)}
        confirmLoading={pendingTransition ? busy === `transition:${pendingTransition}` : false}
        okText="确认"
        cancelText="返回"
      >
        <Text>此操作会立即写入工单状态和审计事件，请确认当前处理结论。</Text>
      </Modal>
    </Card>
  );
}
