import { useEffect, useMemo, useState } from "react";
import { Alert, Badge, Button, Card, Descriptions, Empty, Input, Select, Skeleton, Space, Tag, Timeline, Typography } from "antd";
import { FileTextOutlined, PlusOutlined, SendOutlined, ThunderboltOutlined } from "@ant-design/icons";
import { useQuery } from "@tanstack/react-query";
import type { AuthState } from "../../App";
import { api, displayApiError, type Device, type DeviceDiagnosticCapability, type DraftApproval, type WorkOrder } from "../../api/client";
import { CollaborationPanel } from "../../components/CollaborationPanel";
import { ResultCard } from "./ResultCard";
import { DiagnosticAttachmentPanel } from "./DiagnosticAttachmentPanel";
import { useDiagnosticSession } from "./useDiagnosticSession";
import { useWorkOrderEvents } from "./useWorkOrderEvents";

const { Text, Title } = Typography;

function streamLabel(value: "idle" | "connected" | "fallback") {
  return value === "connected" ? "流已连接" : value === "fallback" ? "历史补偿中" : "尚未连接";
}

function workOrderStatus(value: WorkOrder["status"]) {
  return { submitted: "已提交", assigned: "已分派", processing: "处理中", resolved: "已解决", closed: "已关闭", draft: "草稿", cancelled: "已取消", rejected: "已拒绝", reopened: "已重新打开" }[value] ?? value;
}

function capabilityIntentLabel(value: string): string {
  return { configuration_organization: "配置组织", buddy_error_code_scope: "错误码范围", motion_calibration_reference: "运动校准" }[value] ?? value;
}

function firmwareLabel(value: string): string {
  return { klipper: "Klipper", prusa_buddy: "Prusa Buddy" }[value] ?? value;
}

function DeviceContext({ device, loading, error, onRetry, capabilities, capabilitiesLoading, capabilitiesError, onRetryCapabilities }: { device?: Device; loading: boolean; error?: unknown; onRetry: () => void; capabilities: DeviceDiagnosticCapability[]; capabilitiesLoading: boolean; capabilitiesError?: unknown; onRetryCapabilities: () => void }) {
  return (
    <Card className="workspace-card context-card" variant="borderless">
      <Text className="header-eyebrow">DEVICE CONTEXT</Text>
      <Title level={4}>设备与覆盖范围</Title>
      {error ? <Alert type="error" showIcon title="设备列表暂时不可用" description={displayApiError(error)} action={<Button size="small" onClick={onRetry}>重试设备列表</Button>} /> : loading ? <Skeleton active title={{ width: "56%" }} paragraph={{ rows: 2, width: ["92%", "68%"] }} /> : !device ? <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="请先选择或登记一台设备" /> : <Space orientation="vertical" className="full-width" size="middle">
        <div className="registered-device"><Text strong>{device.brand} · {device.model}</Text><Text type="secondary">该设备将作为本次诊断范围，系统会在每轮继续核对固件和问题类型。</Text></div>
        <div className="capability-catalog" aria-live="polite">
          <Text strong>当前已发布能力</Text>
          {capabilitiesError ? <Alert type="warning" showIcon title="能力目录暂时不可用" description={displayApiError(capabilitiesError)} action={<Button size="small" onClick={onRetryCapabilities}>重试能力目录</Button>} /> : capabilitiesLoading ? <Skeleton active title={false} paragraph={{ rows: 1, width: "76%" }} /> : capabilities.length > 0 ? <Space wrap>{capabilities.map((value) => <Tag key={value.capabilityId} color={value.riskLevel === "high" ? "red" : value.riskLevel === "medium" ? "gold" : "cyan"}>{capabilityIntentLabel(value.intent)} · {firmwareLabel(value.firmwareFamily)}</Tag>)}</Space> : <Text type="secondary">当前设备尚无已发布能力；仍可提交问题，系统会按范围规则安全转人工。</Text>}
        </div>
      </Space>}
    </Card>
  );
}

function WorkOrderRail({ auth, order, orders, draft, events, streamState, loading, error, onRetry, onSelect, onConfirm, confirming }: { auth: AuthState; order?: WorkOrder; orders: WorkOrder[]; draft?: DraftApproval["draft"]; events: ReturnType<typeof useWorkOrderEvents>["events"]; streamState: ReturnType<typeof useWorkOrderEvents>["streamState"]; loading: boolean; error?: unknown; onRetry: () => void; onSelect: (id: string) => void; onConfirm: () => void; confirming: boolean }) {
  return (
    <aside className="work-order-rail">
      <Card className="workspace-card" variant="borderless" title="人工接管">
        {draft ? (
          <Space orientation="vertical" className="full-width" size="middle">
            <Text type="secondary">当前诊断生成了需要人工确认的工单草稿。</Text>
            <Descriptions column={1} size="small"><Descriptions.Item label="优先级"><Tag color={draft.suggestedPriority === "urgent" ? "red" : "gold"}>{draft.suggestedPriority}</Tag></Descriptions.Item><Descriptions.Item label="描述">{draft.description}</Descriptions.Item></Descriptions>
            <Button type="primary" onClick={onConfirm} loading={confirming}>确认创建工单</Button>
          </Space>
        ) : <Text type="secondary">需要人工介入时，系统会在此提供一次性确认的工单草稿。</Text>}
      </Card>
      <Card className="workspace-card" variant="borderless" title="工单进度" extra={<Badge status={streamState === "connected" ? "processing" : streamState === "fallback" ? "warning" : "default"} text={streamLabel(streamState)} />}>
        {error ? <Alert type="error" showIcon title="工单列表暂时不可用" description={displayApiError(error)} action={<Button size="small" onClick={onRetry}>重试工单列表</Button>} /> : loading ? <Skeleton active title={{ width: "52%" }} paragraph={{ rows: 2, width: ["88%", "65%"] }} /> : orders.length > 0 ? <Select className="full-width" aria-label="选择工单" value={order?.id} options={orders.map((value) => ({ value: value.id, label: `${value.number} · ${workOrderStatus(value.status)}` }))} onChange={onSelect} /> : <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无可见工单" />}
        {order && <Space orientation="vertical" className="full-width rail-stack" size="middle">
          <Descriptions column={1} size="small"><Descriptions.Item label="状态"><Tag>{workOrderStatus(order.status)}</Tag></Descriptions.Item><Descriptions.Item label="优先级">{order.priority ?? "normal"}</Descriptions.Item></Descriptions>
          {events.length > 0 ? <Timeline className="event-timeline" items={events.slice(-5).map((event) => ({ children: `${event.type} · ${new Date(event.createdAt).toLocaleString()}` }))} /> : <Text type="secondary">正在等待或读取事件记录。</Text>}
          <CollaborationPanel token={auth.token} user={auth.user} order={order} eventFeed={{ events, streamState }} />
        </Space>}
      </Card>
    </aside>
  );
}

export function DiagnosticWorkspace({ auth }: { auth: AuthState }) {
  const [selectedDeviceId, setSelectedDeviceId] = useState("");
  const [newDeviceBrand, setNewDeviceBrand] = useState("");
  const [newDeviceModel, setNewDeviceModel] = useState("");
  const [question, setQuestion] = useState("");
  const [selectedAttachmentIds, setSelectedAttachmentIds] = useState<string[]>([]);
  const [selectedOrderId, setSelectedOrderId] = useState("");
  const [deviceActionError, setDeviceActionError] = useState("");
  const [registeringDevice, setRegisteringDevice] = useState(false);

  const devicesQuery = useQuery({ queryKey: ["devices"], queryFn: () => api.listDevices(auth.token) });
  const capabilitiesQuery = useQuery({ queryKey: ["device-diagnostic-capabilities", selectedDeviceId], queryFn: () => api.listDeviceDiagnosticCapabilities(auth.token, selectedDeviceId), enabled: Boolean(selectedDeviceId) });
  const workOrdersQuery = useQuery({ queryKey: ["work-orders"], queryFn: () => api.listWorkOrders(auth.token) });
  const diagnosticSession = useDiagnosticSession({ token: auth.token, deviceId: selectedDeviceId });
  const selectedDevice = useMemo(() => devicesQuery.data?.items.find((device) => device.id === selectedDeviceId), [devicesQuery.data, selectedDeviceId]);
  const selectedOrder = useMemo(() => workOrdersQuery.data?.items.find((order) => order.id === selectedOrderId) ?? workOrdersQuery.data?.items[0], [selectedOrderId, workOrdersQuery.data]);
  const { events, streamState: workOrderStreamState } = useWorkOrderEvents(auth.token, selectedOrder?.id);

  useEffect(() => {
    const devices = devicesQuery.data?.items;
    if (!devices) return;
    if (selectedDeviceId && devices.some((device) => device.id === selectedDeviceId)) return;
    setSelectedDeviceId(devices[0]?.id ?? "");
  }, [devicesQuery.data, selectedDeviceId]);
  useEffect(() => { if (!selectedOrderId && workOrdersQuery.data?.items[0]) setSelectedOrderId(workOrdersQuery.data.items[0].id); }, [selectedOrderId, workOrdersQuery.data]);
  function selectDevice(deviceID: string) {
    setSelectedDeviceId(deviceID);
    setDeviceActionError("");
    setSelectedAttachmentIds([]);
    diagnosticSession.reset();
  }
  async function registerDevice() {
    const brand = newDeviceBrand.trim();
    const model = newDeviceModel.trim();
    if (!brand || !model) {
      setDeviceActionError("请填写设备品牌和型号后再登记。");
      return;
    }
    setRegisteringDevice(true);
    setDeviceActionError("");
    try {
      const device = await api.createDevice(auth.token, { brand, model });
      setNewDeviceBrand("");
      setNewDeviceModel("");
      setSelectedDeviceId(device.id);
      diagnosticSession.reset();
      await devicesQuery.refetch();
    } catch (error) {
      setDeviceActionError(displayApiError(error));
    } finally {
      setRegisteringDevice(false);
    }
  }
  async function startDiagnosis() {
    setDeviceActionError("");
    if (await diagnosticSession.send(question, selectedAttachmentIds)) setQuestion("");
  }
  function startNewDiagnosis() {
    setDeviceActionError("");
    diagnosticSession.reset();
    setQuestion("");
    setSelectedAttachmentIds([]);
  }
  const actionError = diagnosticSession.error || deviceActionError;

  return (
    <section className="workspace-page" aria-label="诊断工作台">
      <section className="workspace-intro">
        <div><Text className="header-eyebrow">READ-ONLY KNOWLEDGE ASSISTANCE</Text><Title level={1}>从设备上下文开始，再决定是否需要人工处理。</Title><Text type="secondary">诊断建议与正式工单分离；没有充分引用时，系统应安全转人工。</Text></div>
        <Badge status={diagnosticSession.streamState === "connected" ? "processing" : diagnosticSession.streamState === "fallback" ? "warning" : "default"} text={streamLabel(diagnosticSession.streamState)} />
      </section>
      <section className="workspace-grid">
        <aside className="device-rail">
          <Card className="workspace-card model-picker-card" variant="borderless">
            <Text className="header-eyebrow">DEVICE SCOPE</Text><Title level={4}>选择已登记设备</Title>
            <Select aria-label="已登记设备" data-testid="device-selector" value={selectedDeviceId || undefined} className="full-width" placeholder="选择设备" loading={devicesQuery.isLoading} options={(devicesQuery.data?.items ?? []).map((device) => ({ value: device.id, label: `${device.brand} · ${device.model}` }))} onChange={selectDevice} />
            <Space orientation="vertical" className="device-registration" size="small">
              <Text type="secondary">没有合适的设备？登记后再开始诊断。</Text>
              <Input aria-label="新设备品牌" value={newDeviceBrand} maxLength={120} placeholder="品牌，例如 Voron" onChange={(event) => setNewDeviceBrand(event.target.value)} />
              <Input aria-label="新设备型号" value={newDeviceModel} maxLength={120} placeholder="型号，例如 V2.4" onChange={(event) => setNewDeviceModel(event.target.value)} />
              <Button icon={<PlusOutlined />} loading={registeringDevice} onClick={() => void registerDevice()}>登记新设备</Button>
            </Space>
          </Card>
          <DeviceContext device={selectedDevice} loading={registeringDevice || devicesQuery.isLoading} error={devicesQuery.error} onRetry={() => void devicesQuery.refetch()} capabilities={capabilitiesQuery.data?.items ?? []} capabilitiesLoading={capabilitiesQuery.isLoading} capabilitiesError={capabilitiesQuery.error} onRetryCapabilities={() => void capabilitiesQuery.refetch()} />
          <Card className="workspace-card evidence-note" variant="borderless"><ThunderboltOutlined /><div><Text strong>安全优先</Text><Text type="secondary">涉及固件写入、真实设备控制或范围不明时，检索链路会保留空证据并转人工。</Text></div></Card>
        </aside>
        <section className="diagnosis-stage" aria-label="诊断会话">
          <Card className="workspace-card composer-card" variant="borderless">
            <div className="composer-heading"><div><Text className="header-eyebrow">DIAGNOSTIC INTAKE</Text><Title level={3}>描述当前故障</Title></div><Space orientation="vertical" size={2} align="end">{diagnosticSession.sessionId && <Text type="secondary">会话 {diagnosticSession.sessionId.slice(0, 8)} · {streamLabel(diagnosticSession.streamState)}</Text>}<Button aria-label="新建诊断" type="link" icon={<PlusOutlined />} disabled={!selectedDeviceId} onClick={startNewDiagnosis}>新建诊断</Button></Space></div>
            <Input.TextArea aria-label="诊断问题" rows={6} maxLength={6000} showCount value={question} onChange={(event) => setQuestion(event.target.value)} placeholder="描述设备状态、报错、已尝试过的步骤和安全限制。" />
            <DiagnosticAttachmentPanel token={auth.token} sessionId={diagnosticSession.sessionId || undefined} selectedIds={selectedAttachmentIds} onSelectionChange={setSelectedAttachmentIds} />
            {diagnosticSession.followUpQuestions.length > 0 && <div className="follow-up-questions"><Text type="secondary">可在同一会话中补充：</Text><Space wrap>{diagnosticSession.followUpQuestions.map((value) => <Button key={value} size="small" onClick={() => setQuestion(value)}>{value}</Button>)}</Space></div>}
            <div className="composer-actions"><Text type="secondary">{selectedDevice ? "系统只使用已批准资料；没有直接证据时会明确交接。" : "请先选择或登记设备，以便系统在受控范围内开始诊断。"}</Text><Button aria-label={diagnosticSession.sessionId ? "继续诊断" : "开始受控诊断"} data-testid="start-diagnosis" type="primary" icon={<SendOutlined />} loading={diagnosticSession.isSending} disabled={!selectedDeviceId || !question.trim()} onClick={() => void startDiagnosis()}>{diagnosticSession.sessionId ? "继续诊断" : "开始受控诊断"}</Button></div>
          </Card>
          {actionError && <Alert className="workspace-alert" type="error" showIcon title={actionError} />}
          {diagnosticSession.visibleResult ? <ResultCard result={diagnosticSession.visibleResult} messageId={diagnosticSession.visibleMessageId} outcome={diagnosticSession.visibleOutcome} onOutcome={(value) => void diagnosticSession.submitOutcome(value)} /> : <Card className="workspace-card blank-result" variant="borderless"><FileTextOutlined /><Title level={4}>等待诊断输入</Title><Text type="secondary">提交问题后，这里会展示摘要、建议、风险与可访问引用。</Text></Card>}
        </section>
        <WorkOrderRail auth={auth} order={selectedOrder} orders={workOrdersQuery.data?.items ?? []} draft={diagnosticSession.visibleDraft} events={events} streamState={workOrderStreamState} loading={workOrdersQuery.isLoading} error={workOrdersQuery.error} onRetry={() => void workOrdersQuery.refetch()} onSelect={setSelectedOrderId} onConfirm={() => void diagnosticSession.confirmDraft()} confirming={diagnosticSession.isConfirming} />
      </section>
    </section>
  );
}
