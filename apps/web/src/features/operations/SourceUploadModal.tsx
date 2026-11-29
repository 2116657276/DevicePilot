import { useRef, useState } from "react";
import { Alert, App as AntApp, Button, Form, Input, Modal, Select, Space, Upload, type UploadFile } from "antd";
import { InboxOutlined } from "@ant-design/icons";
import { api, displayApiError, newIdempotencyKey, type KnowledgeSourceManifest } from "../../api/client";

type FormValues = {
  sourceId: string;
  title: string;
  publisher: string;
  canonicalUrl: string;
  termsUrl?: string;
  revision: string;
  license: string;
  allowedUse: string;
  fileMediaType: KnowledgeSourceManifest["fileMediaType"];
  documentType: KnowledgeSourceManifest["documentType"];
  language: string;
  applicableBrands?: string;
  applicableModels?: string;
  applicableFirmwareFamilies?: string;
  applicableFirmwareVersions?: string;
  knowledgeLayer?: NonNullable<KnowledgeSourceManifest["knowledgeLayer"]>;
  visibility: KnowledgeSourceManifest["visibility"];
  notes?: string;
  file?: UploadFile[];
};

export type SourceUploadValues = Omit<FormValues, "file">;

const knowledgeFileMediaTypes = [
  "application/pdf",
  "text/html",
  "text/markdown",
  "text/x-markdown",
  "text/plain",
  "application/ini",
  "text/ini",
  "text/x-ini",
  "text/yaml",
  "application/yaml",
  "application/x-yaml",
  "text/x-c",
  "text/x-c++",
  "text/x-cpp",
  "application/x-c",
] as const satisfies readonly KnowledgeSourceManifest["fileMediaType"][];

const knowledgeDocumentTypes = ["manual", "configuration", "fault_code", "faq", "safety", "case"] as const satisfies readonly KnowledgeSourceManifest["documentType"][];

const supportedKnowledgeFileExtensions = ".pdf,.html,.htm,.md,.markdown,.txt,.ini,.cfg,.yaml,.yml,.c,.cc,.cpp,.h,.hpp";

function splitValues(value?: string) {
  return (value ?? "").split(",").map((item) => item.trim()).filter(Boolean);
}

async function sha256(file: File) {
  const bytes = await file.arrayBuffer();
  const digest = await crypto.subtle.digest("SHA-256", bytes);
  return Array.from(new Uint8Array(digest)).map((value) => value.toString(16).padStart(2, "0")).join("");
}

export async function buildPendingManifest(values: SourceUploadValues, file: File): Promise<KnowledgeSourceManifest> {
  return {
    sourceId: values.sourceId.trim(), title: values.title.trim(), publisher: values.publisher.trim(), canonicalUrl: values.canonicalUrl.trim(),
    retrievedAt: new Date().toISOString(), revision: values.revision.trim(), license: values.license.trim(), termsUrl: values.termsUrl?.trim() || undefined,
    allowedUse: values.allowedUse.trim(), contentSha256: await sha256(file), fileMediaType: values.fileMediaType,
    applicableBrands: splitValues(values.applicableBrands), applicableModels: splitValues(values.applicableModels),
    applicableFirmwareFamilies: splitValues(values.applicableFirmwareFamilies), applicableFirmwareVersions: splitValues(values.applicableFirmwareVersions),
    knowledgeLayer: values.knowledgeLayer ?? "exact_model", documentType: values.documentType, language: values.language.trim(),
    allowExternalProcessing: false, visibility: values.visibility, reviewStatus: "pending", notes: values.notes?.trim() || undefined,
  };
}

export function SourceUploadModal({ open, token, onClose, onCreated }: { open: boolean; token: string; onClose: () => void; onCreated: () => Promise<void> }) {
  const { message } = AntApp.useApp();
  const [form] = Form.useForm<FormValues>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const pendingSubmission = useRef<{ fingerprint: string; key: string; manifest: KnowledgeSourceManifest } | undefined>(undefined);

  async function submit(values: FormValues) {
    const file = values.file?.[0]?.originFileObj;
    if (!file) { setError("请选择需要登记的原始文件。"); return; }
    setBusy(true); setError("");
    try {
      const candidate = await buildPendingManifest(values, file);
      const fingerprint = JSON.stringify({ ...candidate, retrievedAt: "" });
      if (pendingSubmission.current?.fingerprint !== fingerprint) pendingSubmission.current = { fingerprint, key: newIdempotencyKey(), manifest: candidate };
      await api.createKnowledgeSource(token, pendingSubmission.current.manifest, file, pendingSubmission.current.key);
      pendingSubmission.current = undefined;
      form.resetFields();
      await onCreated();
      message.success("资料已按 pending 状态登记");
      onClose();
    } catch (submitError) { setError(displayApiError(submitError)); } finally { setBusy(false); }
  }

  return (
    <Modal title="登记新的本机资料" open={open} width={760} destroyOnHidden onCancel={onClose} footer={null}>
      <p className="modal-intro">新资料将以 <strong>pending</strong> 登记并保留本地处理，外发许可始终关闭。浏览器会在提交前计算文件 SHA-256，服务端会再次校验。</p>
      {error && <Alert className="form-alert" type="error" showIcon title={error} />}
      <Form form={form} layout="vertical" initialValues={{ fileMediaType: "text/markdown", documentType: "manual", language: "zh-CN", knowledgeLayer: "exact_model", visibility: "internal" }} onFinish={(values) => void submit(values)}>
        <div className="form-grid two-col">
          <Form.Item name="sourceId" label="来源 ID" rules={[{ required: true, message: "请输入来源 ID" }]}><Input placeholder="vendor-model-manual-2026" /></Form.Item>
          <Form.Item name="revision" label="固定 revision" rules={[{ required: true, message: "请输入 revision" }]}><Input placeholder="commit、版本或取得时间" /></Form.Item>
          <Form.Item name="title" label="标题" rules={[{ required: true, message: "请输入标题" }]}><Input /></Form.Item>
          <Form.Item name="publisher" label="发布者" rules={[{ required: true, message: "请输入发布者" }]}><Input /></Form.Item>
        </div>
        <Form.Item name="canonicalUrl" label="原始来源 URL" rules={[{ required: true, type: "url", message: "请输入有效 URL" }]}><Input /></Form.Item>
        <div className="form-grid two-col">
          <Form.Item name="termsUrl" label="条款 URL（可选）" rules={[{ type: "url", message: "请输入有效 URL" }]}><Input /></Form.Item>
          <Form.Item name="license" label="许可证" rules={[{ required: true, message: "请输入许可证或版本" }]}><Input placeholder="例如 GPL-3.0-only" /></Form.Item>
        </div>
        <Form.Item name="allowedUse" label="允许用途依据" rules={[{ required: true, message: "说明本地索引与引用的依据" }]}><Input.TextArea rows={2} placeholder="仅填写可核验的本地用途依据。" /></Form.Item>
        <div className="form-grid three-col">
          <Form.Item name="fileMediaType" label="文件类型" rules={[{ required: true }]}><Select options={knowledgeFileMediaTypes.map((value) => ({ value, label: value }))} /></Form.Item>
          <Form.Item name="documentType" label="资料类型" rules={[{ required: true }]}><Select options={knowledgeDocumentTypes.map((value) => ({ value, label: value }))} /></Form.Item>
          <Form.Item name="language" label="语言" rules={[{ required: true }]}><Input /></Form.Item>
        </div>
        <div className="form-grid two-col">
          <Form.Item name="applicableBrands" label="适用品牌"><Input placeholder="用英文逗号分隔" /></Form.Item>
          <Form.Item name="applicableModels" label="适用型号"><Input placeholder="用英文逗号分隔" /></Form.Item>
          <Form.Item name="applicableFirmwareFamilies" label="固件族"><Input placeholder="例如 marlin, klipper" /></Form.Item>
          <Form.Item name="applicableFirmwareVersions" label="固件版本"><Input placeholder="用英文逗号分隔" /></Form.Item>
          <Form.Item name="knowledgeLayer" label="证据层级"><Select options={[["exact_model", "具体型号"], ["model_family", "型号族"], ["firmware_ecosystem", "固件生态"], ["generic_repair", "通用维修"]].map(([value, label]) => ({ value, label }))} /></Form.Item>
          <Form.Item name="visibility" label="可见范围"><Select options={["internal", "public", "private"].map((value) => ({ value, label: value }))} /></Form.Item>
        </div>
        <Form.Item name="notes" label="审核备注"><Input.TextArea rows={2} /></Form.Item>
        <Form.Item name="file" label="原始文件" valuePropName="fileList" getValueFromEvent={(event) => event?.fileList} rules={[{ required: true, message: "请选择原始文件" }]}>
          <Upload.Dragger beforeUpload={() => false} maxCount={1} accept={supportedKnowledgeFileExtensions} aria-label="原始资料文件"><p className="ant-upload-drag-icon"><InboxOutlined /></p><p className="ant-upload-text">拖入或选择原始资料文件</p><p className="ant-upload-hint">仅支持 PDF、HTML、Markdown、文本、INI、YAML 和 C/C++ 源码；服务端会再次校验哈希、媒体类型和来源登记。</p></Upload.Dragger>
        </Form.Item>
        <Space className="modal-actions"><Button onClick={onClose}>取消</Button><Button type="primary" htmlType="submit" loading={busy}>计算哈希并登记</Button></Space>
      </Form>
    </Modal>
  );
}
