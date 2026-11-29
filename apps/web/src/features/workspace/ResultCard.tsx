import { Alert, Button, Card, Divider, Space, Tag, Typography } from "antd";
import { LinkOutlined, SafetyOutlined } from "@ant-design/icons";
import type { DiagnosticOutcome, DiagnosticResult } from "../../api/client";
import { diagnosticStages } from "./diagnosticStages";

const { Paragraph, Text } = Typography;

function layerLabel(value?: string): string {
  return {
    exact_model: "具体型号",
    model_family: "型号族",
    firmware_ecosystem: "固件生态",
    generic_repair: "通用维修",
  }[value ?? ""] ?? "证据层级未标注";
}

function capabilityStatusLabel(value?: string): string {
  return { supported: "已发布能力", needs_clarification: "需要澄清范围", boundary: "超出发布范围" }[value ?? ""] ?? "能力范围未标注";
}

function capabilityStatusColor(value?: string): string {
  return { supported: "green", needs_clarification: "gold", boundary: "red" }[value ?? ""] ?? "default";
}

function evidenceStatusLabel(value?: string): string {
  return { sufficient: "证据充分", missing: "缺少证据", conflict: "证据冲突", not_applicable: "暂不适用" }[value ?? ""] ?? "证据状态未标注";
}

type TrailStatus = "complete" | "current" | "pending";

function calibrationTrail(result: DiagnosticResult): Array<{ id: string; label: string; detail: string; status: TrailStatus }> | undefined {
  if (result.capability?.capabilityId !== "voron-v24-motion-calibration") return undefined;
  const supported = result.capability.status === "supported";
  const contextConfirmed = (result.confirmedInformation?.length ?? 0) > 0 || Boolean(result.capability.scope?.firmwareFamily);
  const evidence = result.evidenceAssessment?.status;
  const evidenceComplete = evidence === "sufficient";
  const evidenceCurrent = evidence === "missing" || evidence === "conflict";
  return [
    { id: "scope", label: "范围匹配", detail: supported ? "型号与已发布运动校准能力匹配。" : result.capability.reason, status: supported ? "complete" : "current" },
    { id: "context", label: "上下文确认", detail: contextConfirmed ? "已确认设备型号与固件上下文。" : "等待补充型号或固件信息。", status: supported && contextConfirmed ? "complete" : "current" },
    { id: "evidence", label: "证据绑定", detail: evidenceComplete ? "引用已通过 Go 证据门禁。" : evidenceCurrent ? "引用不足或存在冲突，暂停自动结论。" : "等待进入证据核对。", status: evidenceComplete ? "complete" : evidenceCurrent ? "current" : "pending" },
    { id: "action", label: "受控下一步", detail: result.shouldEscalate ? "已保留人工接管，不执行未授权动作。" : "只展示已验证的下一步建议。", status: result.shouldEscalate || evidenceComplete ? "complete" : "pending" },
  ];
}

function ResultList({ title, values, empty }: { title: string; values?: string[]; empty: string }) {
  return (
    <section className="result-list-section">
      <Text className="section-kicker">{title}</Text>
      {values && values.length > 0 ? <ul className="result-list">{values.map((item, index) => <li key={`${item}-${index}`}>{item}</li>)}</ul> : <Text type="secondary">{empty}</Text>}
    </section>
  );
}

const outcomeLabels: Record<DiagnosticOutcome, string> = {
  resolved: "已解决",
  still_investigating: "继续排查",
  needs_handoff: "需要人工",
};

export function ResultCard({ result, messageId, outcome, onOutcome }: { result: DiagnosticResult; messageId?: string; outcome?: DiagnosticOutcome; onOutcome?: (value: DiagnosticOutcome) => void }) {
  const stages = diagnosticStages(result);
  const trail = calibrationTrail(result);
  return (
    <Card className="diagnostic-result-card" variant="borderless" data-testid="diagnostic-result">
      <div className="result-card-heading">
        <div>
          <Text className="header-eyebrow">DIAGNOSTIC NOTE</Text>
          <Typography.Title level={3}>可核验的诊断建议</Typography.Title>
        </div>
        {result.shouldEscalate ? <Tag color="gold" icon={<SafetyOutlined />}>建议人工接管</Tag> : <Tag color="green">已给出受控建议</Tag>}
      </div>
      <Space orientation="vertical" size="large" className="full-width">
        {stages.length > 0 && <ol className="diagnostic-stages" aria-label="诊断阶段">
          {stages.map((stage) => <li key={stage.id} data-status={stage.status}><span className="stage-marker" aria-hidden="true" />{stage.label}</li>)}
        </ol>}
        {trail && <section className="calibration-decision-trail" aria-label="校准决策轨迹">
          <Text className="section-kicker">校准决策轨迹</Text>
          <ol className="diagnostic-stages calibration-trail" aria-label="校准决策轨迹">
            {trail.map((step) => <li key={step.id} data-status={step.status}><span className="stage-marker" aria-hidden="true" /><div><Text strong>{step.label}</Text><br /><Text type="secondary">{step.detail}</Text></div></li>)}
          </ol>
        </section>}
        <Paragraph className="diagnostic-summary">{result.summary}</Paragraph>
        {result.shouldEscalate && <Alert showIcon type="warning" title={`建议转人工${result.handoffReason ? `：${result.handoffReason}` : ""}`} />}
        {result.errorClass && <Tag color="orange">错误分类：{result.errorClass}</Tag>}
        {result.capability && <Alert
          showIcon
          type={result.capability.status === "supported" ? "success" : result.capability.status === "needs_clarification" ? "warning" : "error"}
          title={<Space><Tag color={capabilityStatusColor(result.capability.status)}>{capabilityStatusLabel(result.capability.status)}</Tag>{result.capability.capabilityId && <Text>{result.capability.capabilityId}</Text>}</Space>}
          description={<Space orientation="vertical" size={2}><Text>{result.capability.reason}</Text>{result.capability.scope && <Text type="secondary">范围：{result.capability.scope.brand} · {result.capability.scope.model} · {result.capability.scope.firmwareFamily}</Text>}</Space>}
        />}
        {result.evidenceAssessment && <Alert
          showIcon
          type={result.evidenceAssessment.status === "sufficient" ? "success" : result.evidenceAssessment.status === "not_applicable" ? "info" : "warning"}
          title={`${evidenceStatusLabel(result.evidenceAssessment.status)} · ${result.evidenceAssessment.citationCount}/${result.evidenceAssessment.requiredCitationCount} 条引用`}
          description={result.evidenceAssessment.reason}
        />}
        <div className="result-two-column">
          <ResultList title="依据" values={result.evidence} empty="当前没有可用的依据摘要。" />
          <ResultList title="建议步骤" values={result.steps} empty="当前没有可安全展示的步骤。" />
          <ResultList title="风险" values={result.risks} empty="未记录额外风险。" />
          <ResultList title="本轮已确认" values={result.confirmedInformation} empty="暂无结构化确认事实。" />
          <ResultList title="下一步追问" values={result.nextQuestions?.length ? result.nextQuestions : result.missingInformation?.length ? result.missingInformation : result.uncertainty} empty="暂无额外确认项。" />
        </div>
        <Divider titlePlacement="start">引用</Divider>
        {result.citations.length > 0 ? (
          <ul className="citation-list">
            {result.citations.map((citation, index) => (
              <li key={`${citation.documentId}:${citation.revisionId}:${citation.section}:${index}`}>
                <div className="citation-item">
                  <div className="citation-heading"><Text strong>{citation.title}</Text><Tag>{layerLabel(citation.knowledgeLayer)}</Tag></div>
                  <Text type="secondary">{citation.section}{citation.page ? ` · 第 ${citation.page} 页` : ""}</Text>
                  <Text>{citation.excerpt}</Text>
                  <a href={citation.sourceUrl} target="_blank" rel="noreferrer"><LinkOutlined /> 打开来源</a>
                </div>
              </li>
            ))}
          </ul>
        ) : <Text type="secondary">当前结果没有可验证引用，建议继续人工确认。</Text>}
        {messageId && onOutcome && <section className="diagnostic-outcome-feedback" aria-label="诊断结果反馈">
          <Text className="section-kicker">结果反馈</Text>
          <Text type="secondary">这条建议对当前问题的帮助程度（可随时更正）</Text>
          <Space wrap>
            {(Object.keys(outcomeLabels) as DiagnosticOutcome[]).map((value) => <Button key={value} type={outcome === value ? "primary" : "default"} onClick={() => onOutcome(value)}>{outcomeLabels[value]}</Button>)}
          </Space>
        </section>}
        {result.toolSummaries && result.toolSummaries.length > 0 && (
          <details className="tool-summary-details">
            <summary>查看工具摘要</summary>
            <ul className="tool-summary-list">{result.toolSummaries.map((item, index) => <li key={`${item.toolName}:${index}`}><Tag>{item.status}</Tag><Text>{item.toolName}</Text><Text type="secondary">{item.resultSummary || ""}</Text></li>)}</ul>
          </details>
        )}
      </Space>
    </Card>
  );
}
