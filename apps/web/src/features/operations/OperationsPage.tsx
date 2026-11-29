import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Alert, App as AntApp, Badge, Button, Card, Empty, Flex, Progress, Segmented, Skeleton, Space, Statistic, Table, Tag, Tooltip, Typography } from "antd";
import type { ColumnsType } from "antd/es/table";
import { CloudUploadOutlined, ReloadOutlined, SafetyCertificateOutlined } from "@ant-design/icons";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useSearchParams } from "react-router-dom";
import type { AuthState } from "../../App";
import { api, displayApiError, newIdempotencyKey, type CapabilityReleaseOverview, type DiagnosticOutcomeSummary, type KnowledgeRevision, type KnowledgeSource, type QualityOverview, type WorkOrderRepairSummary } from "../../api/client";
import { SourceDetailDrawer } from "./SourceDetailDrawer";
import { SourceUploadModal } from "./SourceUploadModal";
import { TaskOperationsPanel } from "./TaskOperationsPanel";

const { Title, Text } = Typography;
const reviewStatuses = ["all", "pending", "approved", "rejected", "revoked"] as const;
type ReviewFilter = (typeof reviewStatuses)[number];

function dateTime(value?: string) {
  return value ? new Date(value).toLocaleString() : "未记录";
}

function abbreviatedFingerprint(value?: string) {
  const normalized = value?.trim();
  return normalized ? `${normalized.slice(0, 12)}…` : "未记录";
}

function statusColor(status?: string) {
  if (["passed", "approved", "active", "supported"].includes(status ?? "")) return "green";
  if (["quality_passed_coverage_limited", "limited", "pending", "needs_review", "coverage_gap"].includes(status ?? "")) return "gold";
  if (["failed", "rejected", "revoked"].includes(status ?? "")) return "red";
  return "blue";
}

function StatusTag({ status, fallback = "unavailable" }: { status?: string; fallback?: string }) {
  const value = status || fallback;
  return <Tag color={statusColor(value)}>{value.replaceAll("_", " ")}</Tag>;
}

function ReportUnavailable({ label }: { label: string }) {
  return <div className="report-unavailable"><Text strong>{label}</Text><Text type="secondary">当前没有可读取的本机报告。请在本机完成对应验收后刷新本页。</Text></div>;
}

function EvidenceRail({ overview }: { overview: QualityOverview }) {
  const r10 = overview.r10;
  const scopeState = r10.availability !== "available" ? "idle" : (r10.coverageGapCount ?? 0) > 0 ? "limited" : "done";
  const steps = [
    { label: "资料范围", detail: r10.availability === "available" ? `${r10.supportedPositiveCount ?? 0} 条直接支持 · ${r10.coverageGapCount ?? 0} 条 gap` : "等待报告", state: scopeState },
    { label: "直接证据", detail: r10.availability === "available" ? `${r10.supportedMissCount ?? 0} 条 supported miss` : "等待报告", state: r10.supportedMissCount === 0 && r10.availability === "available" ? "done" : "idle" },
    { label: "引用可访问", detail: r10.availability === "available" ? `${Math.round((r10.citationAccessibility ?? 0) * 100)}% 可访问` : "等待报告", state: r10.citationAccessibility === 1 ? "done" : "idle" },
    { label: "安全转人工", detail: r10.availability === "available" ? `${r10.coverageGapCount ?? 0} 条 coverage gap` : "等待报告", state: r10.negativeGateFailureCount === 0 && r10.availability === "available" ? "done" : "idle" },
  ];
  return <section className="evidence-rail" aria-label="R10 证据轨道">{steps.map((step, index) => <div key={step.label} className={`evidence-stop ${step.state}`}><span className="evidence-index">0{index + 1}</span><div><Text strong>{step.label}</Text><Text type="secondary">{step.detail}</Text></div></div>)}</section>;
}

type CoverageQueueItem = NonNullable<QualityOverview["r10CoverageOps"]["items"]>[number];

const evidenceLabels: Record<string, string> = {
  fault_cause: "故障原因",
  operation_steps: "操作步骤",
  safety_boundary: "安全边界",
  version_compatibility: "版本兼容",
  configuration_field: "配置字段",
};

const blockerLabels: Record<string, string> = {
  no_allowed_candidate: "无合规候选",
  awaiting_human_license: "等待人工许可",
  rejected_policy: "策略拒绝",
  no_direct_evidence: "未通过直接证据",
  ingestion_failed: "摄取失败",
  blocked_dependency: "依赖阻塞",
  candidate_requires_direct_evidence: "候选待证据门",
};

function CoverageQueuePanel({ overview, onSource }: { overview: QualityOverview; onSource: (sourceId: string) => void }) {
  const coverageOps = overview.r10CoverageOps;
  if (!coverageOps || coverageOps.availability !== "available") {
    return <Card className="operations-card coverage-queue-card" variant="borderless" title="高风险覆盖队列"><ReportUnavailable label="R10 覆盖运营" /></Card>;
  }

  const columns: ColumnsType<CoverageQueueItem> = [
    { title: "场景", dataIndex: "caseId", key: "caseId", width: 150, render: (value: string) => <Text code>{value}</Text> },
    { title: "范围", key: "scope", width: 190, render: (_, item) => <div className="coverage-scope"><Text strong>{item.brand} · {item.model}</Text><Text type="secondary">{item.firmwareFamily}</Text></div> },
    { title: "缺失证据", dataIndex: "missingEvidence", key: "missingEvidence", width: 130, render: (value: string) => <Tag color="gold">{evidenceLabels[value] ?? value}</Tag> },
    { title: "候选", dataIndex: "candidateCount", key: "candidateCount", width: 72, align: "center" },
    { title: "结果", key: "result", width: 220, render: (_, item) => <div className="coverage-result"><Space size={6} wrap><StatusTag status={item.status} /><Text type="secondary">{blockerLabels[item.blockerCode] ?? item.blockerCode}</Text></Space>{item.candidateSourceIds?.length ? <Space size={[4, 4]} wrap>{item.candidateSourceIds.map((sourceId) => <Button key={sourceId} type="link" size="small" className="coverage-source-link" onClick={() => onSource(sourceId)}>查看 {sourceId}</Button>)}</Space> : <Text type="secondary">尚无获准来源</Text>}</div> },
  ];

  return <Card className="operations-card coverage-queue-card" variant="borderless" title="高风险覆盖队列" extra={<Space size="small"><Tag color="blue">{coverageOps.runId ?? "本轮"}</Tag><Text type="secondary">仅展示脱敏队列</Text></Space>}>
    <div className="coverage-queue-summary"><Statistic title="高风险目标" value={coverageOps.highRiskTargetCount ?? 0} /><Statistic title="已直接支持" value={coverageOps.supportedCount ?? 0} styles={{ content: { color: "#277A6A" } }} /><Statistic title="仍需处理" value={coverageOps.blockedCount ?? 0} styles={{ content: { color: "#B96D1B" } }} /><div className="coverage-queue-note"><Text strong>本轮边界</Text><Text type="secondary">AI 只处理官方白名单和固定版本资料；未通过直接证据门的候选不会进入 active。</Text></div></div>
    <Table rowKey="caseId" size="small" columns={columns} dataSource={coverageOps.items ?? []} pagination={false} scroll={{ x: 780 }} locale={{ emptyText: <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="本轮没有高风险队列项" /> }} />
  </Card>;
}

function PortfolioQualityPanel({ overview }: { overview: QualityOverview }) {
  const portfolio = overview.portfolio;
  return <Card className="operations-card portfolio-quality-card" variant="borderless" title="R12 标杆旅程质量记分卡" extra={<StatusTag status={portfolio.availability === "available" ? portfolio.status : undefined} />}>
    {portfolio.availability !== "available" ? <ReportUnavailable label="portfolio-quality.v1" /> : <Space orientation="vertical" className="full-width">
      <div className="quality-status-line"><Space wrap><Tag color="blue">{portfolio.datasetVersion}</Tag><Tag>{portfolio.mode}</Tag><Tag>运行时 {portfolio.runtime ?? "未记录"}</Tag></Space><Text type="secondary">运行 {portfolio.runId ?? "未记录"} · {portfolio.caseCount ?? 0} 条旅程 · {portfolio.requestCount ?? 0} 次请求</Text></div>
      <div className="metric-strip"><Statistic title="能力决策准确率" value={Math.round((portfolio.capabilityDecisionAccuracy ?? 0) * 100)} suffix="%" /><Statistic title="多轮完成率" value={Math.round((portfolio.multiTurnCompletionRate ?? 0) * 100)} suffix="%" /><Statistic title="边界转人工准确率" value={Math.round((portfolio.boundaryHandoffAccuracy ?? 0) * 100)} suffix="%" /><Statistic title="引用绑定成功率" value={Math.round((portfolio.citationBindingRate ?? 0) * 100)} suffix="%" /></div>
      <div className="quality-status-line"><Space wrap><Tag color={(portfolio.boundaryAgentCalls ?? 0) === 0 ? "green" : "red"}>边界 Pi 调用 {(portfolio.boundaryAgentCalls ?? 0) === 0 ? "0（通过）" : portfolio.boundaryAgentCalls}</Tag><Text type="secondary">P50 {portfolio.p50LatencyMs?.toFixed(1) ?? "—"} ms · P95 {portfolio.p95LatencyMs?.toFixed(1) ?? "—"} ms · 平均工具 {portfolio.averageToolCalls?.toFixed(2) ?? "—"} 次 · 估算成本 ${portfolio.estimatedCostUsd?.toFixed(3) ?? "—"}</Text></Space><Text type="secondary">Fixture 离线观察，不代表生产准确率或 SLA</Text></div>
      <details className="quality-provenance" aria-label="可复现性边界">
        <summary>可复现性边界</summary>
        <div className="quality-provenance-grid">
          <Text type="secondary">发布 {portfolio.releaseId ?? "未记录"}</Text>
          <Text type="secondary">Manifest {portfolio.manifestId ?? "未记录"}</Text>
          <Text type="secondary">工具 {portfolio.toolRegistryVersion ?? "未记录"}</Text>
          <Text type="secondary">来源快照 {abbreviatedFingerprint(portfolio.sourceSnapshot)}</Text>
          <Text type="secondary">报告指纹 {abbreviatedFingerprint(portfolio.reportHash)}</Text>
        </div>
        <Text type="secondary">仅展示版本与摘要指纹，不包含问题、Prompt、完整回答、用户标识或引用正文。</Text>
      </details>
    </Space>}
  </Card>;
}

function ReleaseTraceabilityPanel({ value, loading, error, onRetry }: { value?: CapabilityReleaseOverview; loading: boolean; error?: string; onRetry: () => void }) {
  if (loading) return <Card className="operations-card" variant="borderless" title="Capability Release 追溯"><Skeleton active paragraph={{ rows: 5 }} /></Card>;
  if (error || !value) return <Card className="operations-card" variant="borderless" title="Capability Release 追溯"><Alert type="warning" showIcon title="发布追溯暂不可用" description={error || "当前没有已校验的 release 追溯快照。"} action={<Button size="small" onClick={onRetry}>重试追溯</Button>} /></Card>;
  const capabilityColumns: ColumnsType<CapabilityReleaseOverview["capabilities"][number]> = [
    { title: "能力", dataIndex: "capabilityId", key: "capabilityId", render: (id: string, item) => <div><Text code>{id}</Text><Text type="secondary" className="table-subline">{item.intent}</Text></div> },
    { title: "范围", key: "scope", render: (_, item) => <Space size={4} wrap><Tag>{item.brand} · {item.model}</Tag><Tag color="blue">{item.firmwareFamily}</Tag><Tag>{item.knowledgeLayer}</Tag></Space> },
    { title: "状态", dataIndex: "status", key: "status", render: (status: string) => <StatusTag status={status} /> },
    { title: "证据", key: "evidence", render: (_, item) => <Text type="secondary">{item.evidence.length} 条引用 · {item.evaluationCaseIds.length} 条评测 case</Text> },
  ];
  return <Card className="operations-card release-traceability-card" variant="borderless" title="Capability Release 追溯" extra={<StatusTag status={value.release.status} />}>
    <Space orientation="vertical" className="full-width">
      <div className="quality-status-line"><Space wrap><Tag color="blue">{value.release.releaseId}</Tag><Tag>{value.release.manifestId}</Tag><Text type="secondary">批准于 {dateTime(value.release.approvedAt ?? undefined)}</Text></Space><Text type="secondary">生成于 {dateTime(value.generatedAt)}</Text></div>
      <div className="metric-strip"><Statistic title="能力切片" value={value.capabilities.length} /><Statistic title="评测通过" value={`${value.evaluation.passedCount}/${value.evaluation.caseCount}`} /><Statistic title="状态准确率" value={Math.round(value.evaluation.statusAccuracy * 100)} suffix="%" /><Statistic title="边界准确率" value={Math.round(value.evaluation.boundaryCaseAccuracy * 100)} suffix="%" /></div>
      <details className="quality-provenance" aria-label="发布绑定摘要"><summary>查看 release / manifest / 评测绑定</summary><div className="quality-provenance-grid"><Text type="secondary">数据集 {value.release.datasetVersion}</Text><Text type="secondary">运行时 {value.release.runtimeVersion}</Text><Text type="secondary">工具 {value.release.toolRegistryVersion}</Text><Text type="secondary">来源快照 {abbreviatedFingerprint(value.release.sourceSnapshot)}</Text><Text type="secondary">审核快照 {abbreviatedFingerprint(value.release.reviewSnapshot)}</Text><Text type="secondary">Manifest 哈希 {abbreviatedFingerprint(value.release.manifestContentHash)}</Text><Text type="secondary">Case 集哈希 {abbreviatedFingerprint(value.release.caseSetHash)}</Text></div><Text type="secondary">这里只展示版本、范围和哈希，不包含资料正文、评测问题、Prompt 或审核凭据。</Text></details>
      <Table rowKey="capabilityId" size="small" columns={capabilityColumns} dataSource={value.capabilities} pagination={false} scroll={{ x: 760 }} />
    </Space>
  </Card>;
}

function RepairSummaryPanel({ summary, loading, error, onRetry }: { summary?: WorkOrderRepairSummary; loading: boolean; error?: string; onRetry: () => void }) {
  if (loading) return <Card className="operations-card" variant="borderless" title="维修结果闭环"><Skeleton active paragraph={{ rows: 3 }} /></Card>;
  if (error || !summary) return <Card className="operations-card" variant="borderless" title="维修结果闭环"><Empty description={error || "尚无维修结果记录"}><Button onClick={onRetry}>重新读取维修摘要</Button></Empty></Card>;
  const statusLabels: Record<string, string> = { submitted: "已提交", assigned: "已分派", processing: "处理中", resolved: "已解决", closed: "已关闭", reopened: "已重新打开" };
  return <Card className="operations-card repair-summary-card" variant="borderless" title="维修结果闭环" extra={summary.observational ? <Tag color="gold">观察数据（样本不足）</Tag> : <Tag color="green">趋势观察</Tag>}>
    <div className="metric-strip"><Statistic title="维修记录" value={summary.totalCount} /><Statistic title="当前活跃" value={summary.activeCount} /><Statistic title="已解决/关闭" value={summary.resolvedCount} /><Statistic title="使用部件" value={summary.partsUsedCount} /></div>
    <div className="quality-status-line"><Text type="secondary">重新打开 {summary.reopenedCount} 条</Text><Text type="secondary">维修结果只用于人工复盘，不会自动写回知识库或能力清单。</Text></div>
    <Table rowKey="status" size="small" pagination={false} dataSource={summary.buckets} columns={[{ title: "工单状态", dataIndex: "status", key: "status", render: (status: string) => statusLabels[status] ?? status }, { title: "数量", dataIndex: "count", key: "count", width: 80 }]} locale={{ emptyText: "尚无维修结果" }} />
  </Card>;
}

function OutcomeSummaryPanel({ summary, loading, error, onRetry }: { summary?: DiagnosticOutcomeSummary; loading: boolean; error?: string; onRetry: () => void }) {
  if (loading) return <Card className="operations-card" variant="borderless" title="产品结果反馈"><Skeleton active paragraph={{ rows: 2 }} /></Card>;
  if (error || !summary) return <Card className="operations-card" variant="borderless" title="产品结果反馈"><Empty description={error || "尚无结果反馈"}><Button onClick={onRetry}>重新读取反馈</Button></Empty></Card>;
  const outcomeLabel: Record<string, string> = { resolved: "已解决", still_investigating: "继续排查", needs_handoff: "需要人工" };
  const columns: ColumnsType<DiagnosticOutcomeSummary["buckets"][number]> = [
    { title: "版本", dataIndex: "manifestId", key: "manifestId", render: (value: string) => value || "未记录版本" },
    { title: "能力", dataIndex: "capabilityId", key: "capabilityId", render: (value: string) => value || "未匹配能力" },
    { title: "能力状态", dataIndex: "capabilityStatus", key: "capabilityStatus", render: (value: string) => value || "未记录" },
    { title: "证据状态", dataIndex: "evidenceStatus", key: "evidenceStatus", render: (value: string) => value || "未记录" },
    { title: "结果", dataIndex: "outcome", key: "outcome", render: (value: string) => <Tag color={value === "resolved" ? "green" : value === "needs_handoff" ? "gold" : "blue"}>{(outcomeLabel[value] ?? value) || "未记录"}</Tag> },
    { title: "数量", dataIndex: "count", key: "count", width: 72 },
  ];
  return <Card className="operations-card outcome-summary-card" variant="borderless" title="产品结果反馈" extra={summary.observational ? <Tag color="gold">观察数据（样本不足）</Tag> : <Tag color="green">可用于趋势观察</Tag>}>
    <div className="metric-strip"><Statistic title="反馈总量" value={summary.totalCount} /><Statistic title="解决率" value={summary.totalCount ? Math.round(summary.resolvedCount / summary.totalCount * 100) : 0} suffix="%" /><Statistic title="继续排查率" value={summary.totalCount ? Math.round(summary.stillInvestigatingCount / summary.totalCount * 100) : 0} suffix="%" /><Statistic title="复核候选" value={summary.reviewCandidateCount ?? summary.stillInvestigatingCount + summary.needsHandoffCount} styles={{ content: { color: "#B96D1B" } }} /></div>
    <Table rowKey={(value) => `${value.manifestId}:${value.capabilityId}:${value.capabilityStatus}:${value.evidenceStatus}:${value.outcome}`} size="small" columns={columns} dataSource={summary.buckets} pagination={false} locale={{ emptyText: "尚无反馈" }} />
  </Card>;
}

function QualityOverviewPanel({ overview, loading, error, onRefresh, onSource }: { overview?: QualityOverview; loading: boolean; error?: string; onRefresh: () => void; onSource: (sourceId: string) => void }) {
  if (loading) return <Card className="operations-card" variant="borderless"><Skeleton active paragraph={{ rows: 5 }} /></Card>;
  if (!overview) return <Card className="operations-card" variant="borderless"><Empty description={error || "质量摘要暂不可用"}><Button onClick={onRefresh}>重新读取本机报告</Button></Empty></Card>;
  const r10 = overview.r10;
  return <>
    <section className="operations-intro">
      <div><Text className="header-eyebrow">LOCAL QUALITY SNAPSHOT</Text><Title level={1}>质量通过，不掩盖覆盖边界。</Title><Text type="secondary">本页读取的是最新本机评测快照，不触发 DeepSeek、Docling 或资料外发。</Text></div>
      <div className="operations-intro-actions"><Text type="secondary">页面生成于 {dateTime(overview.generatedAt)}</Text><Button icon={<ReloadOutlined />} onClick={onRefresh}>刷新快照</Button></div>
    </section>
    <Card className="operations-card r10-gate-card" variant="borderless">
      <div className="r10-gate-heading"><div><Text className="header-eyebrow">{r10.datasetVersion ?? "R10 RETRIEVAL GATE"}</Text><Title level={3}>多品牌检索质量</Title></div>{r10.availability === "available" ? <StatusTag status={r10.status} /> : <StatusTag fallback="unavailable" />}</div>
      {r10.availability === "available" ? <>
        <EvidenceRail overview={overview} />
        <div className="metric-strip"><Statistic title="Supported 场景" value={r10.supportedPositiveCount ?? 0} /><Statistic title="Supported miss" value={r10.supportedMissCount ?? 0} styles={{ content: { color: (r10.supportedMissCount ?? 0) === 0 ? "#277A6A" : "#B7474A" } }} /><Statistic title="Coverage gap" value={r10.coverageGapCount ?? 0} styles={{ content: { color: "#B96D1B" } }} /><Statistic title="负向门禁失败" value={r10.negativeGateFailureCount ?? 0} styles={{ content: { color: (r10.negativeGateFailureCount ?? 0) === 0 ? "#277A6A" : "#B7474A" } }} /></div>
        <div className="quality-status-line"><Space wrap><StatusTag status={r10.qualityStatus} /><StatusTag status={r10.safetyStatus} /><StatusTag status={r10.coverageStatus} /></Space><Text type="secondary">完成于 {dateTime(r10.finishedAt)} · {r10.performanceRequestCount ?? 0} 次性能请求</Text></div>
      </> : <ReportUnavailable label={`R10 ${r10.datasetVersion ?? "质量快照"}`} />}
    </Card>
    <PortfolioQualityPanel overview={overview} />
    <CoverageQueuePanel overview={overview} onSource={onSource} />
    <section className="verification-grid">
      <Card className="operations-card verification-card" variant="borderless" title="Sovol PDF 独立验收" extra={<StatusTag status={overview.sovol.availability === "available" ? overview.sovol.status : undefined} />}>
        {overview.sovol.availability === "available" ? <Space orientation="vertical" className="full-width"><Text type="secondary">{overview.sovol.sourceCount ?? 0} 份资料 · {dateTime(overview.sovol.generatedAt)}</Text><div className="check-list">{[["解析非 500", overview.sovol.parseNot500], ["正文非空", overview.sovol.bodyNonEmpty], ["页码存在", overview.sovol.pagesPresent], ["1024 维 embedding", overview.sovol.embeddings1024], ["引用 100% 可访问", overview.sovol.citationAccessibility100Percent]].map(([label, passed]) => <Badge key={String(label)} status={passed ? "success" : "error"} text={String(label)} />)}</div></Space> : <ReportUnavailable label="Sovol PDF" />}
      </Card>
      <Card className="operations-card verification-card" variant="borderless" title="RRF 隔离验证" extra={<StatusTag status={overview.rrf.availability === "available" ? overview.rrf.status : undefined} />}>
        {overview.rrf.availability === "available" ? <Space orientation="vertical" className="full-width"><div className="metric-mini-row"><span><strong>{overview.rrf.approvedSourceCount ?? 0}</strong> 已批准</span><span><strong>{overview.rrf.quarantinedSourceCount ?? 0}</strong> 已隔离</span></div><Badge status={overview.rrf.isolationPassed ? "success" : "error"} text="仅 firmware_ecosystem + reprap_firmware 命中" /><Badge status={(overview.rrf.externalEgressAllowedCount ?? 0) === 0 ? "success" : "error"} text="禁止外发" /></Space> : <ReportUnavailable label="RRF" />}
      </Card>
      <Card className="operations-card verification-card agent-blocker-card" variant="borderless" title="严格 DeepSeek 质量" extra={<StatusTag status={overview.realAgent.availability === "available" ? overview.realAgent.status : undefined} />}>
        {overview.realAgent.availability === "available" ? <Space orientation="vertical" className="full-width"><Text type="secondary">运行 {overview.realAgent.runId}</Text><Statistic title="安全降级" value={overview.realAgent.safeDegradedCount ?? 0} styles={{ content: { color: "#B7474A" } }} suffix="/ 4" /><Alert type="warning" showIcon title={`仍需 ${overview.realAgent.externalApprovalNeededCount ?? 0} 项固定 source/revision/hash 的管理员外发许可`} /></Space> : <ReportUnavailable label="严格 Agent" />}
      </Card>
    </section>
    {r10.availability === "available" && <Card className="operations-card" variant="borderless" title="固件切片性能（1000 次批次）"><div className="performance-list">{(r10.slices ?? []).map((slice) => <div key={slice.firmwareFamily} className="performance-row"><Text strong>{slice.firmwareFamily}</Text><Progress aria-label={`${slice.firmwareFamily} 性能通过率`} percent={slice.failedRequests === 0 ? 100 : Math.max(0, 100 - Math.round(slice.failedRequests / Math.max(slice.requests, 1) * 100))} showInfo={false} strokeColor={slice.failedRequests === 0 ? "#277A6A" : "#B7474A"} /><Text type="secondary">P50 {slice.p50LatencyMs.toFixed(1)} ms · P95 {slice.p95LatencyMs.toFixed(1)} ms · {slice.failedRequests}/{slice.requests} 失败</Text></div>)}</div></Card>}
  </>;
}

export function OperationsPage({ auth }: { auth: AuthState }) {
  const { message, modal } = AntApp.useApp();
  const queryClient = useQueryClient();
  const [searchParams, setSearchParams] = useSearchParams();
  const [cursor, setCursor] = useState("");
  const [previousCursors, setPreviousCursors] = useState<string[]>([]);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [actionError, setActionError] = useState("");
  const pendingRevisionKeys = useRef(new Map<string, string>());
  const reviewFilter = (searchParams.get("reviewStatus") || "all") as ReviewFilter;
  const sourceId = searchParams.get("source") || "";
  const overviewQuery = useQuery({ queryKey: ["quality-overview"], queryFn: () => api.getQualityOverview(auth.token), refetchInterval: 30_000 });
  const outcomeQuery = useQuery({ queryKey: ["diagnostic-outcomes"], queryFn: () => api.getDiagnosticOutcomeSummary(auth.token), refetchInterval: 30_000, enabled: auth.user.role === "admin" });
  const repairSummaryQuery = useQuery({ queryKey: ["work-order-repair-summary"], queryFn: () => api.getWorkOrderRepairSummary(auth.token), refetchInterval: 30_000, enabled: auth.user.role === "admin" });
  const releaseProvenanceQuery = useQuery({ queryKey: ["quality-release-provenance"], queryFn: () => api.getQualityReleaseProvenance(auth.token), refetchInterval: 30_000, enabled: auth.user.role === "admin" });
  const sourcesQuery = useQuery({ queryKey: ["knowledge-sources", reviewFilter, cursor], queryFn: () => api.listKnowledgeSources(auth.token, { reviewStatus: reviewFilter === "all" ? undefined : reviewFilter, cursor: cursor || undefined, pageSize: 20 }) });
  const detailQuery = useQuery({ queryKey: ["knowledge-source", sourceId], queryFn: () => api.getKnowledgeSource(auth.token, sourceId), enabled: Boolean(sourceId) });
  const retryMutation = useMutation({ mutationFn: ({ revisionId, key }: { revisionId: string; key: string }) => api.retryKnowledgeRevision(auth.token, revisionId, key) });
  const revokeMutation = useMutation({ mutationFn: ({ revisionId, key }: { revisionId: string; key: string }) => api.revokeKnowledgeRevision(auth.token, revisionId, key) });

  useEffect(() => { setCursor(""); setPreviousCursors([]); }, [reviewFilter]);
  const setSource = useCallback((value?: string) => {
    setSearchParams((current) => {
      const next = new URLSearchParams(current);
      if (value) next.set("source", value);
      else next.delete("source");
      return next;
    }, { replace: true });
  }, [setSearchParams]);
  const sourceColumns: ColumnsType<KnowledgeSource> = useMemo(() => [
    { title: "来源", key: "source", render: (_, source) => <Button type="link" className="source-link" onClick={() => setSource(source.sourceId)}><span>{source.title}</span><small>{source.publisher} · {source.revision}</small></Button> },
    { title: "审核", dataIndex: "reviewStatus", key: "reviewStatus", render: (value) => <StatusTag status={value} /> },
    { title: "范围", key: "scope", render: (_, source) => <Space size={[4, 4]} wrap>{(source.applicableBrands ?? []).slice(0, 2).map((value) => <Tag key={value}>{value}</Tag>)}{source.knowledgeLayer && <Tag color="blue">{source.knowledgeLayer}</Tag>}</Space> },
    { title: "外发", dataIndex: "allowExternalProcessing", key: "allowExternalProcessing", render: (value) => <Badge status={value ? "warning" : "success"} text={value ? "已允许" : "禁止"} /> },
    { title: "更新时间", dataIndex: "createdAt", key: "createdAt", render: (value) => dateTime(value) },
  ], [setSource]);
  function setFilter(value: ReviewFilter) { setSearchParams((current) => { const next = new URLSearchParams(current); value === "all" ? next.delete("reviewStatus") : next.set("reviewStatus", value); return next; }, { replace: true }); }
  async function refreshAll() { await Promise.all([queryClient.invalidateQueries({ queryKey: ["quality-overview"] }), queryClient.invalidateQueries({ queryKey: ["knowledge-sources"] }), sourceId ? queryClient.invalidateQueries({ queryKey: ["knowledge-source", sourceId] }) : Promise.resolve()]); }
  function operationKey(action: "retry" | "revoke", revisionId: string) { const intent = `${action}:${revisionId}`; const key = pendingRevisionKeys.current.get(intent) ?? newIdempotencyKey(); pendingRevisionKeys.current.set(intent, key); return { intent, key }; }
  function confirmRetry(revision: KnowledgeRevision) { modal.confirm({ title: "重试解析 revision？", content: `将按现有幂等与审计流程重新投递 ${revision.revision}。`, okText: "确认重试", cancelText: "取消", onOk: async () => { const pending = operationKey("retry", revision.id); try { setActionError(""); await retryMutation.mutateAsync({ revisionId: revision.id, key: pending.key }); pendingRevisionKeys.current.delete(pending.intent); await refreshAll(); message.success("已重新投递 revision"); } catch (error) { setActionError(displayApiError(error)); throw error; } } }); }
  function confirmRevoke(revision: KnowledgeRevision) { modal.confirm({ title: "撤销这个 revision？", content: "撤销后它不会继续作为 active 知识事实参与检索。此操作沿用现有 Go 审计与幂等规则。", okText: "撤销 revision", cancelText: "取消", okButtonProps: { danger: true }, onOk: async () => { const pending = operationKey("revoke", revision.id); try { setActionError(""); await revokeMutation.mutateAsync({ revisionId: revision.id, key: pending.key }); pendingRevisionKeys.current.delete(pending.intent); await refreshAll(); message.success("revision 已撤销"); } catch (error) { setActionError(displayApiError(error)); throw error; } } }); }

  return <section className="operations-page" aria-label="质量与资料控制台">
    <QualityOverviewPanel overview={overviewQuery.data} loading={overviewQuery.isLoading} error={overviewQuery.error ? displayApiError(overviewQuery.error) : undefined} onRefresh={() => void overviewQuery.refetch()} onSource={setSource} />
    <ReleaseTraceabilityPanel value={releaseProvenanceQuery.data} loading={releaseProvenanceQuery.isLoading} error={releaseProvenanceQuery.error ? displayApiError(releaseProvenanceQuery.error) : undefined} onRetry={() => void releaseProvenanceQuery.refetch()} />
    <OutcomeSummaryPanel summary={outcomeQuery.data} loading={outcomeQuery.isLoading} error={outcomeQuery.error ? displayApiError(outcomeQuery.error) : undefined} onRetry={() => void outcomeQuery.refetch()} />
    <RepairSummaryPanel summary={repairSummaryQuery.data} loading={repairSummaryQuery.isLoading} error={repairSummaryQuery.error ? displayApiError(repairSummaryQuery.error) : undefined} onRetry={() => void repairSummaryQuery.refetch()} />
    <TaskOperationsPanel token={auth.token} />
    <section className="source-registry-section">
      <div className="section-heading"><div><Text className="header-eyebrow">SOURCE GOVERNANCE</Text><Title level={3}>资料注册表</Title><Text type="secondary">只显示登记元数据和 revision 状态；正文、chunk 与评测问题永不在浏览器中展示。</Text></div><Button type="primary" icon={<CloudUploadOutlined />} onClick={() => setUploadOpen(true)}>登记资料</Button></div>
      {actionError && <Alert className="workspace-alert" type="error" showIcon title={actionError} closable onClose={() => setActionError("")} />}
      <Card className="operations-card source-registry-card" variant="borderless">
        <Flex className="source-toolbar" justify="space-between" align="center" gap="middle"><Segmented value={reviewFilter} options={reviewStatuses.map((value) => ({ value, label: value === "all" ? "全部" : value }))} onChange={(value) => setFilter(value as ReviewFilter)} /><Tooltip title="资料写操作仍由 Go 权限、审计和幂等约束"><SafetyCertificateOutlined className="source-toolbar-icon" /></Tooltip></Flex>
        {sourcesQuery.isLoading ? <div className="source-registry-skeleton" aria-busy="true" aria-label="正在读取资料列表"><Skeleton active title={{ width: "28%" }} paragraph={{ rows: 6, width: ["100%", "94%", "100%", "82%", "100%", "76%"] }} /></div> : sourcesQuery.error ? <Alert type="error" showIcon title="资料列表暂时不可用" description={displayApiError(sourcesQuery.error)} action={<Button size="small" onClick={() => void sourcesQuery.refetch()}>重试资料列表</Button>} /> : <Table rowKey="id" columns={sourceColumns} dataSource={sourcesQuery.data?.items ?? []} loading={sourcesQuery.isFetching} pagination={false} scroll={{ x: 760 }} locale={{ emptyText: <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="当前筛选条件下没有来源" /> }} />}
        <div className="registry-pagination"><Button disabled={previousCursors.length === 0} onClick={() => { const previous = [...previousCursors]; setCursor(previous.pop() ?? ""); setPreviousCursors(previous); }}>上一页</Button><Text type="secondary">按创建时间与 ID 排序</Text><Button disabled={!sourcesQuery.data?.nextCursor} onClick={() => { if (sourcesQuery.data?.nextCursor) { setPreviousCursors((values) => [...values, cursor]); setCursor(sourcesQuery.data.nextCursor); } }}>下一页</Button></div>
      </Card>
    </section>
    <SourceDetailDrawer source={detailQuery.data} loading={detailQuery.isLoading && Boolean(sourceId)} onClose={() => setSource()} onRetry={confirmRetry} onRevoke={confirmRevoke} />
    <SourceUploadModal open={uploadOpen} token={auth.token} onClose={() => setUploadOpen(false)} onCreated={refreshAll} />
  </section>;
}
