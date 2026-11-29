import { Button, Card, Input, Space, Typography } from "antd";
import { PlusOutlined, SendOutlined } from "@ant-design/icons";
import type { Device } from "../../api/client";
import { DiagnosticAttachmentPanel } from "./DiagnosticAttachmentPanel";
import type { DiagnosisStreamState } from "./useDiagnosticSession";
import { streamLabel } from "./workspaceLabels";

const { Text, Title } = Typography;

export type DiagnosticComposerProps = {
  token: string;
  selectedDevice?: Device;
  selectedDeviceId: string;
  sessionId?: string;
  streamState: DiagnosisStreamState;
  question: string;
  onQuestionChange: (value: string) => void;
  selectedAttachmentIds: string[];
  onAttachmentSelectionChange: (ids: string[]) => void;
  followUpQuestions: string[];
  onSend: () => void;
  onNewDiagnosis: () => void;
  isSending: boolean;
};

/** Keeps message composition, follow-up prompts and attachment selection in one
 * boundary so the workspace only orchestrates queries and session state. */
export function DiagnosticComposer({
  token,
  selectedDevice,
  selectedDeviceId,
  sessionId,
  streamState,
  question,
  onQuestionChange,
  selectedAttachmentIds,
  onAttachmentSelectionChange,
  followUpQuestions,
  onSend,
  onNewDiagnosis,
  isSending,
}: DiagnosticComposerProps) {
  return (
    <Card className="workspace-card composer-card" variant="borderless">
      <div className="composer-heading">
        <div>
          <Text className="header-eyebrow">DIAGNOSTIC INTAKE</Text>
          <Title level={3}>描述当前故障</Title>
        </div>
        <Space orientation="vertical" size={2} align="end">
          {sessionId && <Text type="secondary">会话 {sessionId.slice(0, 8)} · {streamLabel(streamState)}</Text>}
          <Button aria-label="新建诊断" type="link" icon={<PlusOutlined />} disabled={!selectedDeviceId} onClick={onNewDiagnosis}>新建诊断</Button>
        </Space>
      </div>
      <Input.TextArea aria-label="诊断问题" rows={6} maxLength={6000} showCount value={question} onChange={(event) => onQuestionChange(event.target.value)} placeholder="描述设备状态、报错、已尝试过的步骤和安全限制。" />
      <DiagnosticAttachmentPanel token={token} sessionId={sessionId} selectedIds={selectedAttachmentIds} onSelectionChange={onAttachmentSelectionChange} />
      {followUpQuestions.length > 0 && (
        <div className="follow-up-questions">
          <Text type="secondary">可在同一会话中补充：</Text>
          <Space wrap>{followUpQuestions.map((value) => <Button key={value} size="small" onClick={() => onQuestionChange(value)}>{value}</Button>)}</Space>
        </div>
      )}
      <div className="composer-actions">
        <Text type="secondary">{selectedDevice ? "系统只使用已批准资料；没有直接证据时会明确交接。" : "请先选择或登记设备，以便系统在受控范围内开始诊断。"}</Text>
        <Button aria-label={sessionId ? "继续诊断" : "开始受控诊断"} data-testid="start-diagnosis" type="primary" icon={<SendOutlined />} loading={isSending} disabled={!selectedDeviceId || !question.trim()} onClick={onSend}>{sessionId ? "继续诊断" : "开始受控诊断"}</Button>
      </div>
    </Card>
  );
}
