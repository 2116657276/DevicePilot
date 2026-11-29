import { Button, Descriptions, Drawer, Empty, Space, Table, Tag, Typography } from "antd";
import type { ColumnsType } from "antd/es/table";
import { LinkOutlined, ReloadOutlined, StopOutlined } from "@ant-design/icons";
import type { KnowledgeRevision, KnowledgeSource } from "../../api/client";

function ScopeValues({ values, empty = "未限定" }: { values?: string[]; empty?: string }) {
  return values?.length ? <Space size={[4, 4]} wrap>{values.map((value) => <Tag key={value}>{value}</Tag>)}</Space> : <Typography.Text type="secondary">{empty}</Typography.Text>;
}

export function SourceDetailDrawer({ source, loading, onClose, onRetry, onRevoke }: { source?: KnowledgeSource; loading: boolean; onClose: () => void; onRetry: (revision: KnowledgeRevision) => void; onRevoke: (revision: KnowledgeRevision) => void }) {
  const columns: ColumnsType<KnowledgeRevision> = [
    { title: "Revision", dataIndex: "revision", key: "revision", width: 160 },
    { title: "状态", dataIndex: "status", key: "status", render: (value) => <Tag>{value}</Tag> },
    { title: "解析器", dataIndex: "parserVersion", key: "parserVersion", render: (value) => value || "未开始" },
    { title: "更新时间", dataIndex: "updatedAt", key: "updatedAt", render: (value) => new Date(value).toLocaleString() },
    { title: "操作", key: "actions", render: (_, revision) => <Space size="small">{["failed", "needs_review"].includes(revision.status) && <Button size="small" icon={<ReloadOutlined />} onClick={() => onRetry(revision)}>重试</Button>}{revision.status !== "revoked" && <Button size="small" danger icon={<StopOutlined />} onClick={() => onRevoke(revision)}>撤销</Button>}</Space> },
  ];
  return (
    <Drawer title="来源与 revision 详情" size={720} open={Boolean(source) || loading} onClose={onClose} loading={loading} destroyOnHidden>
      {source ? <Space orientation="vertical" size="large" className="full-width source-detail">
        <div><Typography.Title level={4}>{source.title}</Typography.Title><Typography.Text type="secondary">{source.publisher} · {source.sourceId}</Typography.Text></div>
        <Descriptions column={1} bordered size="small">
          <Descriptions.Item label="审核状态"><Tag color={source.reviewStatus === "approved" ? "green" : source.reviewStatus === "rejected" ? "red" : "gold"}>{source.reviewStatus}</Tag></Descriptions.Item>
          <Descriptions.Item label="外发处理">{source.allowExternalProcessing ? "已允许（需固定许可依据）" : "禁止"}</Descriptions.Item>
          <Descriptions.Item label="知识层级">{source.knowledgeLayer ?? "exact_model"}</Descriptions.Item>
          <Descriptions.Item label="许可证">{source.license}</Descriptions.Item>
          <Descriptions.Item label="允许用途">{source.allowedUse}</Descriptions.Item>
          <Descriptions.Item label="内容哈希"><Typography.Text code copyable>{source.contentSha256}</Typography.Text></Descriptions.Item>
          <Descriptions.Item label="来源"><a href={source.canonicalUrl} target="_blank" rel="noreferrer"><LinkOutlined /> 打开原始来源</a></Descriptions.Item>
          {source.termsUrl && <Descriptions.Item label="Terms"><a href={source.termsUrl} target="_blank" rel="noreferrer"><LinkOutlined /> 查看条款</a></Descriptions.Item>}
          <Descriptions.Item label="品牌"><ScopeValues values={source.applicableBrands} /></Descriptions.Item>
          <Descriptions.Item label="型号"><ScopeValues values={source.applicableModels} /></Descriptions.Item>
          <Descriptions.Item label="固件族"><ScopeValues values={source.applicableFirmwareFamilies} /></Descriptions.Item>
          <Descriptions.Item label="固件版本"><ScopeValues values={source.applicableFirmwareVersions} /></Descriptions.Item>
          <Descriptions.Item label="审核人">{source.reviewerId ?? "尚未完成审核"}</Descriptions.Item>
          <Descriptions.Item label="审核时间">{source.reviewedAt ? new Date(source.reviewedAt).toLocaleString() : "未记录"}</Descriptions.Item>
          {source.notes && <Descriptions.Item label="备注">{source.notes}</Descriptions.Item>}
        </Descriptions>
        <section><Typography.Title level={5}>不可变 revision</Typography.Title><Table rowKey="id" size="small" scroll={{ x: 620 }} pagination={false} columns={columns} dataSource={source.revisions ?? []} locale={{ emptyText: <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="当前没有 revision 详情" /> }} /></section>
      </Space> : <Empty description="未找到来源详情" />}
    </Drawer>
  );
}
