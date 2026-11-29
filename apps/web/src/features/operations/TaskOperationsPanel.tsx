import { useRef, useState } from "react";
import { Alert, Button, Card, Empty, Select, Skeleton, Space, Table, Tag, Typography } from "antd";
import type { ColumnsType } from "antd/es/table";
import { ReloadOutlined } from "@ant-design/icons";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, displayApiError, newIdempotencyKey, type AdminTask } from "../../api/client";

const { Text } = Typography;

const taskKinds: Array<{ value: AdminTask["kind"]; label: string }> = [
  { value: "diagnostic_attachment_process", label: "诊断附件校验" },
  { value: "knowledge_revision_parse", label: "知识 revision 解析" },
];

const taskStates: Array<{ value: AdminTask["state"]; label: string }> = [
  { value: "available", label: "可执行" },
  { value: "pending", label: "排队中" },
  { value: "running", label: "执行中" },
  { value: "scheduled", label: "已调度" },
  { value: "retryable", label: "可重试" },
  { value: "cancelled", label: "已取消" },
  { value: "completed", label: "已完成" },
  { value: "discarded", label: "已丢弃" },
];

const stateColor: Record<AdminTask["state"], string> = {
  available: "blue",
  pending: "gold",
  running: "cyan",
  scheduled: "blue",
  retryable: "red",
  cancelled: "default",
  completed: "green",
  discarded: "red",
};

function taskKindLabel(kind: AdminTask["kind"]): string {
  return taskKinds.find((item) => item.value === kind)?.label ?? kind;
}

function taskStateLabel(state: AdminTask["state"]): string {
  return taskStates.find((item) => item.value === state)?.label ?? state;
}

function dateTime(value?: string | null): string {
  return value ? new Date(value).toLocaleString() : "未记录";
}

export function TaskOperationsPanel({ token }: { token: string }) {
  const queryClient = useQueryClient();
  const [kind, setKind] = useState<AdminTask["kind"]>();
  const [state, setState] = useState<AdminTask["state"]>();
  const [actionError, setActionError] = useState("");
  const pendingRetryKeys = useRef(new Map<number, string>());
  const tasksQuery = useQuery({
    queryKey: ["admin-tasks", kind, state],
    queryFn: () => api.listAdminTasks(token, { kind, state, pageSize: 30 }),
    refetchInterval: 10_000,
  });
  const retryMutation = useMutation({
    mutationFn: ({ taskId, key }: { taskId: number; key: string }) => api.retryAdminTask(token, taskId, key),
    onSuccess: async (_result, variables) => {
      setActionError("");
      pendingRetryKeys.current.delete(variables.taskId);
      await queryClient.invalidateQueries({ queryKey: ["admin-tasks"] });
    },
    onError: (error) => setActionError(displayApiError(error)),
  });

  const columns: ColumnsType<AdminTask> = [
    { title: "任务", key: "kind", render: (_, task) => <div><Text strong>#{task.id}</Text><div><Text type="secondary">{taskKindLabel(task.kind)}</Text></div></div> },
    { title: "状态", dataIndex: "state", key: "state", render: (value: AdminTask["state"]) => <Tag color={stateColor[value]}>{taskStateLabel(value)}</Tag> },
    { title: "尝试", key: "attempt", render: (_, task) => `${task.attempt} / ${task.maxAttempts}` },
    { title: "创建时间", dataIndex: "createdAt", key: "createdAt", render: (value: string) => dateTime(value) },
    { title: "错误类别", dataIndex: "errorClass", key: "errorClass", render: (value: string | null) => value || "—" },
    { title: "操作", key: "action", render: (_, task) => <Button type="link" size="small" loading={retryMutation.isPending && retryMutation.variables?.taskId === task.id} disabled={!task.retryable} onClick={() => { setActionError(""); const key = pendingRetryKeys.current.get(task.id) ?? newIdempotencyKey(); pendingRetryKeys.current.set(task.id, key); retryMutation.mutate({ taskId: task.id, key }); }}>重试</Button> },
  ];

  return (
    <section className="task-operations-section" aria-label="异步任务运营">
      <div className="section-heading"><div><Text className="header-eyebrow">ASYNC TASK OPERATIONS</Text><Typography.Title level={3}>异步任务状态</Typography.Title><Text type="secondary">仅展示任务类型、状态、尝试次数和脱敏错误类别；不展示任务参数、附件正文或模型内容。</Text></div><Button icon={<ReloadOutlined />} onClick={() => void tasksQuery.refetch()}>刷新</Button></div>
      {actionError && <Alert className="workspace-alert" type="error" showIcon title={actionError} closable onClose={() => setActionError("")} />}
      <Card className="operations-card task-operations-card" variant="borderless">
        <Space className="task-toolbar" wrap>
          <Select allowClear placeholder="全部任务类型" aria-label="任务类型" value={kind} options={taskKinds} onChange={setKind} />
          <Select allowClear placeholder="全部任务状态" aria-label="任务状态" value={state} options={taskStates} onChange={setState} />
        </Space>
        {tasksQuery.isLoading ? <div aria-busy="true" aria-label="正在读取异步任务"><Skeleton active paragraph={{ rows: 5 }} /></div> : tasksQuery.error ? <Alert type="error" showIcon title="异步任务暂时不可用" description={displayApiError(tasksQuery.error)} action={<Button size="small" onClick={() => void tasksQuery.refetch()}>重试</Button>} /> : <Table rowKey="id" columns={columns} dataSource={tasksQuery.data?.items ?? []} loading={tasksQuery.isFetching} pagination={false} scroll={{ x: 760 }} locale={{ emptyText: <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="当前筛选条件下没有异步任务" /> }} />}
      </Card>
    </section>
  );
}
