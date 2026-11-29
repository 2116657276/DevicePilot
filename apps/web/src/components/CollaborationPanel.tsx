import { useEffect, useMemo, useState } from "react";
import { Alert, Button, Card, Input, List, Modal, Select, Space, Spin, Tag, Typography } from "antd";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api, ApiError, displayApiError, type User, type WorkOrder } from "../api/client";

const { Text } = Typography;

type CollaborationPanelProps = {
  token: string;
  user: User;
  order: WorkOrder;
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

export function CollaborationPanel({ token, user, order }: CollaborationPanelProps) {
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

  async function run(action: string, operation: () => Promise<unknown>) {
    setBusy(action);
    setError("");
    try {
      await operation();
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
  }, [order.id]);

  useEffect(() => {
    if (!repairQuery.data || repairQuery.data.workOrderId !== order.id) return;
    setActualFault(repairQuery.data.actualFault);
    setResolution(repairQuery.data.resolution);
    setVerification(repairQuery.data.verification);
    setPartsUsed(repairQuery.data.partsUsed ?? "");
  }, [order.id, repairQuery.data?.updatedAt]);

  async function transition(status: WorkOrder["status"]) {
    setPendingTransition(undefined);
    await run(`transition:${status}`, () => api.transitionWorkOrder(token, order.id, status));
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
      <Space direction="vertical" size="middle" className="full-width">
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

        {error && <Alert showIcon type="error" message={error} />}

        {canAssign && (
          <Space wrap>
            {collaboratorsQuery.error && <Alert type="error" showIcon message="工程师列表暂时不可用" action={<Button size="small" onClick={() => void collaboratorsQuery.refetch()}>重试工程师列表</Button>} />}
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
              onClick={() => void run("assign", () => api.assignWorkOrderTechnician(token, order.id, technicianId))}
            >
              分派工程师
            </Button>
          </Space>
        )}

        <div>
          <Text strong>评论与备注</Text>
          {commentsQuery.isLoading ? <Spin size="small" /> : commentsQuery.error ? <Alert type="error" showIcon message="评论暂时不可用" description={displayApiError(commentsQuery.error)} action={<Button size="small" onClick={() => void commentsQuery.refetch()}>重试评论</Button>} /> : commentsQuery.data && commentsQuery.data.length > 0 ? (
            <List
              size="small"
              dataSource={commentsQuery.data}
              renderItem={(value) => (
                <List.Item>
                  <Space direction="vertical" size={0}>
                    <Space size="small">
                      <Tag color={value.visibility === "internal" ? "orange" : "green"}>{value.visibility === "internal" ? "内部" : "客户可见"}</Tag>
                      <Text type="secondary">{new Date(value.createdAt).toLocaleString()}</Text>
                    </Space>
                    <Text>{value.body}</Text>
                  </Space>
                </List.Item>
              )}
            />
          ) : <Text type="secondary">暂无评论或备注</Text>}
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
            onClick={() => void run("comment", () => api.createWorkOrderComment(token, order.id, visibility, comment.trim()))}
          >
            添加{isStaff && visibility === "internal" ? "内部备注" : "评论"}
          </Button>
        </Space>

        {canRecordRepair && (
          <div className="collaboration-repair-form">
            <Text strong>维修结果</Text>
            {repairQuery.error && !repairResultMissing && <Alert type="error" showIcon message="维修记录暂时不可用" description={displayApiError(repairQuery.error)} action={<Button size="small" onClick={() => void repairQuery.refetch()}>重试维修记录</Button>} />}
            {repairQuery.data && <Alert type="info" showIcon message={`最近记录：${new Date(repairQuery.data.updatedAt).toLocaleString()}`} />}
            <Input aria-label="实际故障" placeholder="实际故障" value={actualFault} onChange={(event) => setActualFault(event.target.value)} />
            <Input.TextArea aria-label="处理方案" placeholder="处理方案" rows={2} value={resolution} onChange={(event) => setResolution(event.target.value)} />
            <Input.TextArea aria-label="验证结果" placeholder="验证结果" rows={2} value={verification} onChange={(event) => setVerification(event.target.value)} />
            <Input aria-label="使用部件" placeholder="使用部件（可选）" value={partsUsed} onChange={(event) => setPartsUsed(event.target.value)} />
            <Button
              type="primary"
              disabled={!actualFault.trim() || !resolution.trim() || !verification.trim()}
              loading={busy === "repair"}
              onClick={() => void run("repair", () => api.saveWorkOrderRepairResult(token, order.id, { actualFault: actualFault.trim(), resolution: resolution.trim(), verification: verification.trim(), partsUsed: partsUsed.trim() }))}
            >
              保存维修结果
            </Button>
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
