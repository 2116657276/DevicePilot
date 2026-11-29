import { Alert, Badge, Button, Card, Descriptions, Empty, Select, Skeleton, Space, Tag, Timeline, Typography } from "antd";
import type { AuthState } from "../../App";
import { displayApiError, type DraftApproval, type WorkOrder, type WorkOrderEvent } from "../../api/client";
import { CollaborationPanel } from "../../components/CollaborationPanel";
import type { WorkOrderStreamState } from "./useWorkOrderEvents";
import { streamLabel, workOrderStatus } from "./workspaceLabels";

const { Text } = Typography;

export type WorkOrderRailProps = {
  auth: AuthState;
  order?: WorkOrder;
  orders: WorkOrder[];
  draft?: DraftApproval["draft"];
  events: WorkOrderEvent[];
  streamState: WorkOrderStreamState;
  loading: boolean;
  error?: unknown;
  onRetry: () => void;
  onSelect: (id: string) => void;
  onConfirm: () => void;
  confirming: boolean;
};

/** Presents the human handoff and work-order event context independently from
 * the diagnostic composer. The rail never owns work-order mutations. */
export function WorkOrderRail({ auth, order, orders, draft, events, streamState, loading, error, onRetry, onSelect, onConfirm, confirming }: WorkOrderRailProps) {
  return (
    <aside className="work-order-rail">
      <Card className="workspace-card" variant="borderless" title="人工接管">
        {draft ? (
          <Space orientation="vertical" className="full-width" size="middle">
            <Text type="secondary">当前诊断生成了需要人工确认的工单草稿。</Text>
            <Descriptions column={1} size="small">
              <Descriptions.Item label="优先级"><Tag color={draft.suggestedPriority === "urgent" ? "red" : "gold"}>{draft.suggestedPriority}</Tag></Descriptions.Item>
              <Descriptions.Item label="描述">{draft.description}</Descriptions.Item>
            </Descriptions>
            <Button type="primary" onClick={onConfirm} loading={confirming}>确认创建工单</Button>
          </Space>
        ) : <Text type="secondary">需要人工介入时，系统会在此提供一次性确认的工单草稿。</Text>}
      </Card>
      <Card className="workspace-card" variant="borderless" title="工单进度" extra={<Badge status={streamState === "connected" ? "processing" : streamState === "fallback" ? "warning" : "default"} text={streamLabel(streamState)} />}>
        {error ? (
          <Alert type="error" showIcon title="工单列表暂时不可用" description={displayApiError(error)} action={<Button size="small" onClick={onRetry}>重试工单列表</Button>} />
        ) : loading ? (
          <Skeleton active title={{ width: "52%" }} paragraph={{ rows: 2, width: ["88%", "65%"] }} />
        ) : orders.length > 0 ? (
          <Select className="full-width" aria-label="选择工单" value={order?.id} options={orders.map((value) => ({ value: value.id, label: `${value.number} · ${workOrderStatus(value.status)}` }))} onChange={onSelect} />
        ) : <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无可见工单" />}
        {order && (
          <Space orientation="vertical" className="full-width rail-stack" size="middle">
            <Descriptions column={1} size="small">
              <Descriptions.Item label="状态"><Tag>{workOrderStatus(order.status)}</Tag></Descriptions.Item>
              <Descriptions.Item label="优先级">{order.priority ?? "normal"}</Descriptions.Item>
            </Descriptions>
            {events.length > 0 ? <Timeline className="event-timeline" items={events.slice(-5).map((event) => ({ key: String(event.sequence), children: `${event.type} · ${new Date(event.createdAt).toLocaleString()}` }))} /> : <Text type="secondary">正在等待或读取事件记录。</Text>}
            <CollaborationPanel token={auth.token} user={auth.user} order={order} eventFeed={{ events, streamState }} />
          </Space>
        )}
      </Card>
    </aside>
  );
}
