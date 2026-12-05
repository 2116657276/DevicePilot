import { useEffect, useMemo, useState } from "react";
import { Alert, Badge, Button, Card, Input, Select, Space, Typography } from "antd";
import { FileTextOutlined, PlusOutlined, ThunderboltOutlined } from "@ant-design/icons";
import { useQuery } from "@tanstack/react-query";
import type { AuthState } from "../../App";
import { api, displayApiError } from "../../api/client";
import { DeviceContext } from "./DeviceContext";
import { DiagnosticComposer } from "./DiagnosticComposer";
import { ResultCard } from "./ResultCard";
import { useDiagnosticSession } from "./useDiagnosticSession";
import { useWorkOrderEvents } from "./useWorkOrderEvents";
import { WorkOrderRail } from "./WorkOrderRail";
import { streamLabel } from "./workspaceLabels";

const { Text, Title } = Typography;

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
    const submittedQuestion = question;
    if (await diagnosticSession.send(submittedQuestion, selectedAttachmentIds)) {
      setQuestion((current) => current === submittedQuestion ? "" : current);
    }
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
          <DiagnosticComposer
            token={auth.token}
            selectedDevice={selectedDevice}
            selectedDeviceId={selectedDeviceId}
            sessionId={diagnosticSession.sessionId || undefined}
            streamState={diagnosticSession.streamState}
            question={question}
            onQuestionChange={setQuestion}
            selectedAttachmentIds={selectedAttachmentIds}
            onAttachmentSelectionChange={setSelectedAttachmentIds}
            followUpQuestions={diagnosticSession.followUpQuestions}
            onSend={() => void startDiagnosis()}
            onNewDiagnosis={startNewDiagnosis}
            isSending={diagnosticSession.isSending}
          />
          {actionError && <Alert className="workspace-alert" type="error" showIcon title={actionError} action={diagnosticSession.canRetry ? <Button size="small" onClick={() => void diagnosticSession.retry()}>重试上一轮</Button> : undefined} />}
          {diagnosticSession.visibleResult ? <ResultCard result={diagnosticSession.visibleResult} messageId={diagnosticSession.visibleMessageId} outcome={diagnosticSession.visibleOutcome} onOutcome={(value) => void diagnosticSession.submitOutcome(value)} /> : <Card className="workspace-card blank-result" variant="borderless"><FileTextOutlined /><Title level={4}>等待诊断输入</Title><Text type="secondary">提交问题后，这里会展示摘要、建议、风险与可访问引用。</Text></Card>}
        </section>
        <WorkOrderRail auth={auth} order={selectedOrder} orders={workOrdersQuery.data?.items ?? []} draft={diagnosticSession.visibleDraft} events={events} streamState={workOrderStreamState} loading={workOrdersQuery.isLoading} error={workOrdersQuery.error} onRetry={() => void workOrdersQuery.refetch()} onSelect={setSelectedOrderId} onConfirm={() => void diagnosticSession.confirmDraft()} confirming={diagnosticSession.isConfirming} />
      </section>
    </section>
  );
}
