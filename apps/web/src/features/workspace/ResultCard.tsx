import { Alert, Card, Divider, List, Space, Tag, Typography } from "antd";
import { LinkOutlined, SafetyOutlined } from "@ant-design/icons";
import type { DiagnosticResult } from "../../api/client";

const { Paragraph, Text } = Typography;

function layerLabel(value?: string): string {
  return {
    exact_model: "具体型号",
    model_family: "型号族",
    firmware_ecosystem: "固件生态",
    generic_repair: "通用维修",
  }[value ?? ""] ?? "证据层级未标注";
}

function ResultList({ title, values, empty }: { title: string; values?: string[]; empty: string }) {
  return (
    <section className="result-list-section">
      <Text className="section-kicker">{title}</Text>
      {values && values.length > 0 ? <List size="small" dataSource={values} renderItem={(item) => <List.Item>{item}</List.Item>} /> : <Text type="secondary">{empty}</Text>}
    </section>
  );
}

export function ResultCard({ result }: { result: DiagnosticResult }) {
  return (
    <Card className="diagnostic-result-card" variant="borderless" data-testid="diagnostic-result">
      <div className="result-card-heading">
        <div>
          <Text className="header-eyebrow">DIAGNOSTIC NOTE</Text>
          <Typography.Title level={3}>可核验的诊断建议</Typography.Title>
        </div>
        {result.shouldEscalate ? <Tag color="gold" icon={<SafetyOutlined />}>建议人工接管</Tag> : <Tag color="green">已给出受控建议</Tag>}
      </div>
      <Space direction="vertical" size="large" className="full-width">
        <Paragraph className="diagnostic-summary">{result.summary}</Paragraph>
        {result.shouldEscalate && <Alert showIcon type="warning" message={`建议转人工${result.handoffReason ? `：${result.handoffReason}` : ""}`} />}
        {result.errorClass && <Tag color="orange">错误分类：{result.errorClass}</Tag>}
        <div className="result-two-column">
          <ResultList title="依据" values={result.evidence} empty="当前没有可用的依据摘要。" />
          <ResultList title="建议步骤" values={result.steps} empty="当前没有可安全展示的步骤。" />
          <ResultList title="风险" values={result.risks} empty="未记录额外风险。" />
          <ResultList title="仍需确认" values={result.missingInformation ?? result.uncertainty} empty="暂无额外确认项。" />
        </div>
        <Divider orientation="left">引用</Divider>
        {result.citations.length > 0 ? (
          <List
            className="citation-list"
            dataSource={result.citations}
            renderItem={(citation) => (
              <List.Item>
                <div className="citation-item">
                  <div className="citation-heading"><Text strong>{citation.title}</Text><Tag>{layerLabel(citation.knowledgeLayer)}</Tag></div>
                  <Text type="secondary">{citation.section}{citation.page ? ` · 第 ${citation.page} 页` : ""}</Text>
                  <Text>{citation.excerpt}</Text>
                  <a href={citation.sourceUrl} target="_blank" rel="noreferrer"><LinkOutlined /> 打开来源</a>
                </div>
              </List.Item>
            )}
          />
        ) : <Text type="secondary">当前结果没有可验证引用，建议继续人工确认。</Text>}
        {result.toolSummaries && result.toolSummaries.length > 0 && (
          <details className="tool-summary-details">
            <summary>查看工具摘要</summary>
            <List size="small" dataSource={result.toolSummaries} renderItem={(item) => <List.Item><Tag>{item.status}</Tag><Text>{item.toolName}</Text><Text type="secondary">{item.resultSummary || ""}</Text></List.Item>} />
          </details>
        )}
      </Space>
    </Card>
  );
}
