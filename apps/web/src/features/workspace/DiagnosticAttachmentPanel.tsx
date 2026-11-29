import { useRef, useState } from "react";
import { Alert, Button, Card, Checkbox, Empty, Skeleton, Space, Tag, Typography, Upload } from "antd";
import { DownloadOutlined, PaperClipOutlined, ReloadOutlined, UploadOutlined } from "@ant-design/icons";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, displayApiError, newIdempotencyKey, type DiagnosticAttachment } from "../../api/client";

const { Text } = Typography;

const attachmentStatus: Record<DiagnosticAttachment["status"], { label: string; color: string }> = {
  uploaded: { label: "待校验", color: "blue" },
  processing: { label: "校验中", color: "gold" },
  ready: { label: "可引用", color: "green" },
  rejected: { label: "已拒绝", color: "red" },
  failed: { label: "校验失败", color: "red" },
};

function formatBytes(value: number): string {
  if (value < 1024) return `${value} B`;
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KiB`;
  return `${(value / 1024 / 1024).toFixed(1)} MiB`;
}

export function DiagnosticAttachmentPanel({
  token,
  sessionId,
  selectedIds,
  onSelectionChange,
}: {
  token: string;
  sessionId?: string;
  selectedIds: string[];
  onSelectionChange: (ids: string[]) => void;
}) {
  const queryClient = useQueryClient();
  const [actionError, setActionError] = useState("");
  const pendingUploadKeys = useRef(new Map<string, string>());
  const attachmentsQuery = useQuery({
    queryKey: ["diagnostic-attachments", sessionId],
    queryFn: () => api.listDiagnosticSessionAttachments(token, sessionId ?? "", { pageSize: 20 }),
    enabled: Boolean(sessionId),
    refetchInterval: (query) => (query.state.data?.items ?? []).some((item) => item.status === "uploaded" || item.status === "processing") ? 2_000 : false,
  });
  const uploadMutation = useMutation({
    mutationFn: ({ file, key }: { file: File; key: string; fingerprint: string }) => api.uploadDiagnosticSessionAttachment(token, sessionId ?? "", file, key),
    onSuccess: async (_result, variables) => {
      setActionError("");
      pendingUploadKeys.current.delete(variables.fingerprint);
      await queryClient.invalidateQueries({ queryKey: ["diagnostic-attachments", sessionId] });
    },
    onError: (error) => setActionError(displayApiError(error)),
  });

  async function downloadAttachment(attachment: DiagnosticAttachment) {
    try {
      const result = await api.downloadDiagnosticAttachment(token, attachment.id);
      window.open(result.url, "_blank", "noopener,noreferrer");
    } catch (error) {
      setActionError(displayApiError(error));
    }
  }

  function toggleSelection(attachment: DiagnosticAttachment, checked: boolean) {
    const next = checked ? [...selectedIds, attachment.id] : selectedIds.filter((id) => id !== attachment.id);
    onSelectionChange([...new Set(next)].slice(0, 5));
  }

  return (
    <Card className="attachment-card" size="small" title={<Space><PaperClipOutlined /><span>受控文本附件</span></Space>} extra={sessionId ? <Text type="secondary">仅可引用已校验文件</Text> : undefined}>
      {!sessionId ? (
        <Alert type="info" showIcon title="先提交一条问题创建诊断会话" description="附件只允许挂在明确的诊断会话下，上传后的正文不会自动注入 Agent。" />
      ) : (
        <Space orientation="vertical" className="full-width" size="small">
          <Text type="secondary">支持日志、Markdown、JSON、YAML 和配置文本，单文件不超过 10 MiB。选择“可引用”附件后再发送追问。</Text>
          {actionError && <Alert type="error" showIcon title={actionError} closable onClose={() => setActionError("")} />}
          <Upload
            accept=".txt,.log,.md,.json,.yaml,.yml,.ini,.conf,.cfg,text/plain,text/markdown,application/json,application/yaml,text/yaml,text/x-log,text/x-ini,text/x-config"
            multiple={false}
            showUploadList={false}
            beforeUpload={(file) => {
              const fingerprint = `${sessionId}\u0000${file.name}\u0000${file.size}\u0000${file.lastModified}\u0000${file.type}`;
              const key = pendingUploadKeys.current.get(fingerprint) ?? newIdempotencyKey();
              pendingUploadKeys.current.set(fingerprint, key);
              uploadMutation.mutate({ file, key, fingerprint });
              return Upload.LIST_IGNORE;
            }}
          >
            <Button icon={<UploadOutlined />} loading={uploadMutation.isPending}>上传文本附件</Button>
          </Upload>
          {attachmentsQuery.isLoading ? <div aria-busy="true" aria-label="正在读取附件列表"><Skeleton active paragraph={{ rows: 3 }} /></div> : attachmentsQuery.error ? <Alert type="error" showIcon title="附件列表暂时不可用" description={displayApiError(attachmentsQuery.error)} action={<Button size="small" icon={<ReloadOutlined />} onClick={() => void attachmentsQuery.refetch()}>重试</Button>} /> : attachmentsQuery.data?.items?.length ? <div className="attachment-list" role="list">
            {(attachmentsQuery.data.items ?? []).map((attachment) => {
              const state = attachmentStatus[attachment.status];
              const selectable = attachment.status === "ready";
              return <div className="attachment-list-item" key={attachment.id} role="listitem"><Space align="start" className="full-width" style={{ justifyContent: "space-between" }}>
                <Space>
                  <Checkbox aria-label={`引用 ${attachment.fileName}`} checked={selectedIds.includes(attachment.id)} disabled={!selectable} onChange={(event) => toggleSelection(attachment, event.target.checked)} />
                  <div><Text strong>{attachment.fileName}</Text><div><Text type="secondary">{formatBytes(attachment.sizeBytes)} · {attachment.mediaType}</Text>{" "}<Tag color={state.color}>{state.label}</Tag>{attachment.failureReason && <Text type="danger">{attachment.failureReason}</Text>}</div></div>
                </Space>
                <Button type="link" size="small" icon={<DownloadOutlined />} disabled={!selectable} onClick={() => void downloadAttachment(attachment)}>下载</Button>
              </Space></div>;
            })}
          </div> : <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="尚未上传附件" />}
          {selectedIds.length > 0 && <Text type="secondary">本轮将引用 {selectedIds.length} 个已校验附件。</Text>}
        </Space>
      )}
    </Card>
  );
}
