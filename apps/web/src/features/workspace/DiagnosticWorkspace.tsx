import { useEffect, useMemo, useRef, useState } from "react";
import { Alert, Badge, Button, Card, Descriptions, Empty, Input, Select, Space, Spin, Tag, Timeline, Typography } from "antd";
import { FileTextOutlined, PlusOutlined, SendOutlined, ThunderboltOutlined } from "@ant-design/icons";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { AuthState } from "../../App";
import { api, displayApiError, extractDraftApproval, sanitizeDiagnosticResult, type ApiError, type DiagnosticResult, type DraftApproval, type WorkOrder } from "../../api/client";
import { streamDiagnosis } from "../../api/diagnosis-stream";
import { CollaborationPanel } from "../../components/CollaborationPanel";
import { ResultCard } from "./ResultCard";
import { useWorkOrderEvents } from "./useWorkOrderEvents";
import { DEMO_PRODUCTS, type DemoProduct } from "./catalog";

const { Text, Title } = Typography;

const DEFAULT_QUESTION = "打印十分钟后停止并出现温度错误，请给出安全排查建议。";

function streamLabel(value: "idle" | "connected" | "fallback") {
  return value === "connected" ? "流已连接" : value === "fallback" ? "历史补偿中" : "尚未连接";
}

function workOrderStatus(value: WorkOrder["status"]) {
  return { submitted: "已提交", assigned: "已分派", processing: "处理中", resolved: "已解决", closed: "已关闭", draft: "草稿", cancelled: "已取消", rejected: "已拒绝", reopened: "已重新打开" }[value] ?? value;
}

function DeviceContext({ product, deviceId, loading, error, onRetry, onEnsure }: { product: DemoProduct; deviceId?: string; loading: boolean; error?: unknown; onRetry: () => void; onEnsure: () => void }) {
  return (
    <Card className="workspace-card context-card" variant="borderless">
      <Text className="header-eyebrow">DEVICE CONTEXT</Text>
      <Title level={4}>设备与覆盖范围</Title>
      <Tag color={product.boundary ? "gold" : "cyan"}>{product.coverage}</Tag>
      <Typography.Paragraph type="secondary">前台保留 R7 固定演示切片；它不代表全部 R10 active 型号。</Typography.Paragraph>
      {error ? <Alert type="error" showIcon message="设备列表暂时不可用" description={displayApiError(error)} action={<Button size="small" onClick={onRetry}>重试设备列表</Button>} /> : loading ? <Spin size="small" /> : deviceId ? <div className="registered-device"><Text strong>已登记</Text><Text type="secondary">当前账号已具备该型号的本机设备上下文。</Text></div> : <Button type="primary" icon={<PlusOutlined />} onClick={onEnsure}>登记 {product.model}</Button>}
    </Card>
  );
}

function WorkOrderRail({ auth, order, orders, draft, events, streamState, loading, error, onRetry, onSelect, onConfirm, confirming }: { auth: AuthState; order?: WorkOrder; orders: WorkOrder[]; draft?: DraftApproval["draft"]; events: ReturnType<typeof useWorkOrderEvents>["events"]; streamState: ReturnType<typeof useWorkOrderEvents>["streamState"]; loading: boolean; error?: unknown; onRetry: () => void; onSelect: (id: string) => void; onConfirm: () => void; confirming: boolean }) {
  return (
    <aside className="work-order-rail">
      <Card className="workspace-card" variant="borderless" title="人工接管">
        {draft ? (
          <Space direction="vertical" className="full-width" size="middle">
            <Text type="secondary">当前诊断生成了需要人工确认的工单草稿。</Text>
            <Descriptions column={1} size="small"><Descriptions.Item label="优先级"><Tag color={draft.suggestedPriority === "urgent" ? "red" : "gold"}>{draft.suggestedPriority}</Tag></Descriptions.Item><Descriptions.Item label="描述">{draft.description}</Descriptions.Item></Descriptions>
            <Button type="primary" onClick={onConfirm} loading={confirming}>确认创建工单</Button>
          </Space>
        ) : <Text type="secondary">需要人工介入时，系统会在此提供一次性确认的工单草稿。</Text>}
      </Card>
      <Card className="workspace-card" variant="borderless" title="工单进度" extra={<Badge status={streamState === "connected" ? "processing" : streamState === "fallback" ? "warning" : "default"} text={streamLabel(streamState)} />}>
        {error ? <Alert type="error" showIcon message="工单列表暂时不可用" description={displayApiError(error)} action={<Button size="small" onClick={onRetry}>重试工单列表</Button>} /> : loading ? <Spin size="small" /> : orders.length > 0 ? <Select className="full-width" aria-label="选择工单" value={order?.id} options={orders.map((value) => ({ value: value.id, label: `${value.number} · ${workOrderStatus(value.status)}` }))} onChange={onSelect} /> : <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="暂无可见工单" />}
        {order && <Space direction="vertical" className="full-width rail-stack" size="middle">
          <Descriptions column={1} size="small"><Descriptions.Item label="状态"><Tag>{workOrderStatus(order.status)}</Tag></Descriptions.Item><Descriptions.Item label="优先级">{order.priority ?? "normal"}</Descriptions.Item></Descriptions>
          {events.length > 0 ? <Timeline className="event-timeline" items={events.slice(-5).map((event) => ({ children: `${event.type} · ${new Date(event.createdAt).toLocaleString()}` }))} /> : <Text type="secondary">正在等待或读取事件记录。</Text>}
          <CollaborationPanel token={auth.token} user={auth.user} order={order} />
        </Space>}
      </Card>
    </aside>
  );
}

export function DiagnosticWorkspace({ auth }: { auth: AuthState }) {
  const queryClient = useQueryClient();
  const [selectedProductKey, setSelectedProductKey] = useState(DEMO_PRODUCTS[0].key);
  const [selectedDeviceId, setSelectedDeviceId] = useState("");
  const [question, setQuestion] = useState(DEFAULT_QUESTION);
  const [sessionId, setSessionId] = useState("");
  const [latestResult, setLatestResult] = useState<DiagnosticResult>();
  const [draftApproval, setDraftApproval] = useState<DraftApproval>();
  const [selectedOrderId, setSelectedOrderId] = useState("");
  const [actionError, setActionError] = useState("");
  const [busy, setBusy] = useState<"device" | "diagnosis" | "confirm" | "">("");
  const [diagnosisStreamState, setDiagnosisStreamState] = useState<"idle" | "connected" | "fallback">("idle");
  const lastSequenceRef = useRef(0);
  const selectedProduct = DEMO_PRODUCTS.find((product) => product.key === selectedProductKey) ?? DEMO_PRODUCTS[0];

  const devicesQuery = useQuery({ queryKey: ["devices"], queryFn: () => api.listDevices(auth.token) });
  const workOrdersQuery = useQuery({ queryKey: ["work-orders"], queryFn: () => api.listWorkOrders(auth.token) });
  const historyQuery = useQuery({ queryKey: ["diagnostic-history", sessionId], queryFn: () => api.getDiagnosticSessionHistory(auth.token, sessionId), enabled: Boolean(sessionId), refetchInterval: diagnosisStreamState === "fallback" ? 3_000 : false });
  const matchingDevice = useMemo(() => devicesQuery.data?.items.find((device) => device.brand === selectedProduct.brand && device.model === selectedProduct.model), [devicesQuery.data, selectedProduct]);
  const selectedOrder = useMemo(() => workOrdersQuery.data?.items.find((order) => order.id === selectedOrderId) ?? workOrdersQuery.data?.items[0], [selectedOrderId, workOrdersQuery.data]);
  const historyResult = useMemo(() => [...(historyQuery.data?.messages ?? [])].reverse().find((message) => message.result)?.result, [historyQuery.data]);
  const visibleResult = latestResult ?? historyResult;
  const visibleDraft = draftApproval?.draft ?? visibleResult?.workOrderDraft ?? historyQuery.data?.currentDraft;
  const { events, streamState: workOrderStreamState } = useWorkOrderEvents(auth.token, selectedOrder?.id);

  useEffect(() => { if (matchingDevice && !selectedDeviceId) setSelectedDeviceId(matchingDevice.id); }, [matchingDevice, selectedDeviceId]);
  useEffect(() => { if (!selectedOrderId && workOrdersQuery.data?.items[0]) setSelectedOrderId(workOrdersQuery.data.items[0].id); }, [selectedOrderId, workOrdersQuery.data]);
  useEffect(() => {
    if (!sessionId) return;
    const controller = new AbortController();
    let stopped = false;
    let attempts = 0;
    async function connect() {
      while (!stopped && attempts < 3) {
        try {
          setDiagnosisStreamState("connected");
          await streamDiagnosis(auth.token, sessionId, { lastEventId: lastSequenceRef.current, signal: controller.signal, onEvent: (event) => {
            if (!event.message?.result) return;
            lastSequenceRef.current = Math.max(lastSequenceRef.current, event.message.sequence);
            setLatestResult(sanitizeDiagnosticResult(event.message.result));
            queryClient.invalidateQueries({ queryKey: ["diagnostic-history", sessionId] });
          } });
          if (!stopped) setDiagnosisStreamState("fallback");
          return;
        } catch (error) {
          if (controller.signal.aborted || stopped) return;
          attempts += 1;
          if (attempts >= 3) { setDiagnosisStreamState("fallback"); return; }
          await new Promise((resolve) => window.setTimeout(resolve, 500));
          if (error instanceof Error && error.name === "AbortError") return;
        }
      }
    }
    void connect();
    return () => { stopped = true; controller.abort(); };
  }, [auth.token, queryClient, sessionId]);

  function selectProduct(key: string) {
    setSelectedProductKey(key); setSelectedDeviceId(""); setSessionId(""); setLatestResult(undefined); setDraftApproval(undefined); setActionError(""); setDiagnosisStreamState("idle"); lastSequenceRef.current = 0;
  }
  async function ensureDevice(): Promise<string | undefined> {
    if (selectedDeviceId) return selectedDeviceId;
    if (matchingDevice) { setSelectedDeviceId(matchingDevice.id); return matchingDevice.id; }
    setBusy("device"); setActionError("");
    try {
      const device = await api.createDevice(auth.token, { brand: selectedProduct.brand, model: selectedProduct.model, notes: `R7 多型号前端演示：${selectedProduct.label}` });
      setSelectedDeviceId(device.id); await devicesQuery.refetch(); return device.id;
    } catch (error) { setActionError(displayApiError(error)); return undefined; } finally { setBusy(""); }
  }
  async function startDiagnosis() {
    const deviceId = await ensureDevice();
    if (!deviceId || !question.trim()) return;
    setBusy("diagnosis"); setActionError(""); setLatestResult(undefined); setDraftApproval(undefined);
    try {
      const session = await api.createDiagnosticSession(auth.token, deviceId);
      setSessionId(session.id);
      const result = await api.sendDiagnosticMessage(auth.token, session.id, question.trim());
      setDraftApproval(extractDraftApproval(result));
      setLatestResult(sanitizeDiagnosticResult(result));
      await queryClient.invalidateQueries({ queryKey: ["diagnostic-history", session.id] });
    } catch (error) { setActionError(displayApiError(error)); } finally { setBusy(""); }
  }
  async function confirmDraft() {
    if (!draftApproval) return;
    setBusy("confirm"); setActionError("");
    try {
      await api.confirmWorkOrder(auth.token, draftApproval.draft, draftApproval.confirmationToken);
      setDraftApproval(undefined);
      await Promise.all([queryClient.invalidateQueries({ queryKey: ["work-orders"] }), queryClient.invalidateQueries({ queryKey: ["diagnostic-history", sessionId] })]);
    } catch (error) {
      setActionError(displayApiError(error));
      if ((error as ApiError).code === "conflict") await queryClient.invalidateQueries({ queryKey: ["work-orders"] });
    } finally { setBusy(""); }
  }

  return (
    <section className="workspace-page" aria-label="诊断工作台">
      <section className="workspace-intro">
        <div><Text className="header-eyebrow">READ-ONLY KNOWLEDGE ASSISTANCE</Text><Title level={1}>从设备上下文开始，再决定是否需要人工处理。</Title><Text type="secondary">诊断建议与正式工单分离；没有充分引用时，系统应安全转人工。</Text></div>
        <Badge status={diagnosisStreamState === "connected" ? "processing" : diagnosisStreamState === "fallback" ? "warning" : "default"} text={streamLabel(diagnosisStreamState)} />
      </section>
      <section className="workspace-grid">
        <aside className="device-rail">
          <Card className="workspace-card model-picker-card" variant="borderless">
            <Text className="header-eyebrow">MODEL SCOPE</Text><Title level={4}>选择诊断型号</Title>
            <Select aria-label="诊断型号" data-testid="model-selector" value={selectedProduct.key} className="full-width" options={DEMO_PRODUCTS.map((product) => ({ value: product.key, label: `${product.label} · ${product.coverage}` }))} onChange={selectProduct} />
          </Card>
          <DeviceContext product={selectedProduct} deviceId={selectedDeviceId || matchingDevice?.id} loading={busy === "device" || devicesQuery.isLoading} error={devicesQuery.error} onRetry={() => void devicesQuery.refetch()} onEnsure={() => void ensureDevice()} />
          <Card className="workspace-card evidence-note" variant="borderless"><ThunderboltOutlined /><div><Text strong>安全优先</Text><Text type="secondary">涉及固件写入、真实设备控制或范围不明时，检索链路会保留空证据并转人工。</Text></div></Card>
        </aside>
        <section className="diagnosis-stage" aria-label="诊断会话">
          <Card className="workspace-card composer-card" variant="borderless">
            <div className="composer-heading"><div><Text className="header-eyebrow">DIAGNOSTIC INTAKE</Text><Title level={3}>描述当前故障</Title></div>{sessionId && <Text type="secondary">会话 {sessionId.slice(0, 8)} · {streamLabel(diagnosisStreamState)}</Text>}</div>
            <Input.TextArea aria-label="诊断问题" rows={6} maxLength={6000} showCount value={question} onChange={(event) => setQuestion(event.target.value)} placeholder="描述设备状态、报错、已尝试过的步骤和安全限制。" />
            <div className="composer-actions"><Text type="secondary">系统只使用已批准资料；没有直接证据时会明确交接。</Text><Button aria-label="开始受控诊断" data-testid="start-diagnosis" type="primary" icon={<SendOutlined />} loading={busy === "diagnosis"} disabled={!question.trim()} onClick={() => void startDiagnosis()}>开始受控诊断</Button></div>
          </Card>
          {actionError && <Alert className="workspace-alert" type="error" showIcon message={actionError} />}
          {visibleResult ? <ResultCard result={visibleResult} /> : <Card className="workspace-card blank-result" variant="borderless"><FileTextOutlined /><Title level={4}>等待诊断输入</Title><Text type="secondary">提交问题后，这里会展示摘要、建议、风险与可访问引用。</Text></Card>}
        </section>
        <WorkOrderRail auth={auth} order={selectedOrder} orders={workOrdersQuery.data?.items ?? []} draft={visibleDraft} events={events} streamState={workOrderStreamState} loading={workOrdersQuery.isLoading} error={workOrdersQuery.error} onRetry={() => void workOrdersQuery.refetch()} onSelect={setSelectedOrderId} onConfirm={() => void confirmDraft()} confirming={busy === "confirm"} />
      </section>
    </section>
  );
}
