import type { components } from "./generated";

export type User = components["schemas"]["User"];
export type Device = components["schemas"]["Device"];
export type DeviceDiagnosticCapability = components["schemas"]["DeviceDiagnosticCapability"];
export type DeviceDiagnosticCapabilityList = components["schemas"]["DeviceDiagnosticCapabilityList"];
export type LoginResponse = components["schemas"]["LoginResponse"];
export type DiagnosticSession = components["schemas"]["DiagnosticSession"];
export type DiagnosticSessionHistory = components["schemas"]["DiagnosticSessionHistory"];
export type DiagnosticMessage = components["schemas"]["DiagnosticMessage"];
export type DiagnosticResult = components["schemas"]["DiagnosticResult"];
export type DiagnosticOutcome = components["schemas"]["DiagnosticOutcome"];
export type DiagnosticOutcomeFeedback = components["schemas"]["DiagnosticOutcomeFeedback"];
export type DiagnosticOutcomeSummary = components["schemas"]["DiagnosticOutcomeSummary"];
export type DiagnosticAttachment = components["schemas"]["DiagnosticAttachment"];
export type DiagnosticAttachmentList = components["schemas"]["DiagnosticAttachmentList"];
export type DiagnosticAttachmentDownload = components["schemas"]["DiagnosticAttachmentDownload"];
export type AdminTask = components["schemas"]["AdminTask"];
export type AdminTaskList = components["schemas"]["AdminTaskList"];
export type Citation = components["schemas"]["Citation"];
export type WorkOrderDraft = components["schemas"]["WorkOrderDraft"];
export type WorkOrder = components["schemas"]["WorkOrder"];
export type WorkOrderList = components["schemas"]["WorkOrderList"];
export type WorkOrderQueueSummary = components["schemas"]["WorkOrderQueueSummary"];
export type WorkOrderQueue = components["parameters"]["WorkOrderQueue"];
export type WorkOrderSort = components["parameters"]["WorkOrderSort"];
export type WorkOrderEvent = components["schemas"]["WorkOrderEvent"];
export type WorkOrderEventPage = components["schemas"]["WorkOrderEventPage"];
export type WorkOrderCollaborator = components["schemas"]["WorkOrderCollaborator"];
export type WorkOrderComment = components["schemas"]["WorkOrderComment"];
export type WorkOrderRepairResult = components["schemas"]["WorkOrderRepairResult"];
export type WorkOrderRepairSummary = components["schemas"]["WorkOrderRepairSummary"];
export type KnowledgeSource = components["schemas"]["KnowledgeSource"];
export type KnowledgeSourceList = components["schemas"]["KnowledgeSourceList"];
export type KnowledgeRevision = components["schemas"]["KnowledgeRevision"];
export type KnowledgeSourceManifest = components["schemas"]["KnowledgeSourceManifest"];
export type QualityOverview = components["schemas"]["QualityOverview"];
export type CapabilityReleaseOverview = components["schemas"]["CapabilityReleaseOverview"];
export type Problem = components["schemas"]["Problem"];

export type WorkOrderListOptions = {
  queue?: WorkOrderQueue;
  status?: WorkOrder["status"];
  priority?: WorkOrder["priority"];
  sort?: components["parameters"]["WorkOrderSort"];
  assigneeId?: string;
  cursor?: string;
  pageSize?: number;
};

export type AttachmentListOptions = {
  cursor?: string;
  pageSize?: number;
};

export type AdminTaskListOptions = {
  kind?: AdminTask["kind"];
  state?: AdminTask["state"];
  pageSize?: number;
  beforeId?: number;
};

type CreateDeviceRequest = components["schemas"]["CreateDeviceRequest"];
type RegisterRequest = components["schemas"]["RegisterRequest"];
type LoginRequest = components["schemas"]["LoginRequest"];

export type ApiErrorCode =
  | "validation_error"
  | "unauthorized"
  | "forbidden"
  | "not_found"
  | "conflict"
  | "dependency_unavailable"
  | "knowledge_not_ready"
  | "rate_limited"
  | "protocol_error"
  | "network_error"
  | string;

export class ApiError extends Error {
  readonly code: ApiErrorCode;
  readonly status: number;
  readonly traceId?: string;
  readonly retryAfter?: number;

  constructor(message: string, options: { code: ApiErrorCode; status: number; traceId?: string; retryAfter?: number }) {
    super(message);
    this.name = "ApiError";
    this.code = options.code;
    this.status = options.status;
    this.traceId = options.traceId;
    this.retryAfter = options.retryAfter;
  }
}

const baseURL = (import.meta.env.VITE_API_BASE_URL ?? "/api").replace(/\/$/, "");

let unauthorizedHandler: (() => void) | undefined;

/** Register the application-level response to an expired bearer session. */
export function setUnauthorizedHandler(handler: (() => void) | undefined): void {
  unauthorizedHandler = handler;
}

/** Notify the application shell without coupling transport modules to routing. */
export function reportUnauthorized(): void {
  unauthorizedHandler?.();
}

function urlFor(path: string): string {
  return `${baseURL}${path.startsWith("/") ? path : `/${path}`}`;
}

export function newIdempotencyKey(): string {
  return crypto.randomUUID();
}

function codeForStatus(status: number): ApiErrorCode {
  switch (status) {
    case 400:
    case 422:
      return "validation_error";
    case 401:
      return "unauthorized";
    case 403:
      return "forbidden";
    case 404:
      return "not_found";
    case 409:
      return "conflict";
    case 429:
      return "rate_limited";
    case 501:
      return "knowledge_not_ready";
    case 502:
    case 503:
    case 504:
      return "dependency_unavailable";
    default:
      return `http_${status}`;
  }
}

async function problemFromResponse(response: Response): Promise<Problem | undefined> {
  try {
    const body: unknown = await response.json();
    if (body && typeof body === "object" && "code" in body && "status" in body) {
      return body as Problem;
    }
  } catch {
    // The status code remains useful when the server returns no JSON body.
  }
  return undefined;
}

async function request<T>(path: string, init: RequestInit = {}, token?: string): Promise<T> {
  const headers = new Headers(init.headers);
  headers.set("Accept", "application/json");
  if (init.body && !(init.body instanceof FormData) && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }
  if (token) {
    headers.set("Authorization", `Bearer ${token}`);
  }

  let response: Response;
  try {
    response = await fetch(urlFor(path), { ...init, headers });
  } catch (error) {
    throw new ApiError(error instanceof Error ? error.message : "网络请求失败", {
      code: "network_error",
      status: 0,
    });
  }

  if (!response.ok) {
    if (response.status === 401 && token) {
      reportUnauthorized();
    }
    const problem = await problemFromResponse(response);
    const retryAfterHeader = response.headers.get("Retry-After");
    const retryAfter = retryAfterHeader ? Number(retryAfterHeader) : undefined;
    throw new ApiError(problem?.detail || problem?.title || `请求失败（${response.status}）`, {
      code: problem?.code || codeForStatus(response.status),
      status: response.status,
      traceId: problem?.traceId,
      retryAfter: Number.isFinite(retryAfter) ? retryAfter : undefined,
    });
  }

  if (response.status === 204) {
    return undefined as T;
  }
  try {
    return (await response.json()) as T;
  } catch {
    throw new ApiError("服务返回了无法解析的响应", { code: "protocol_error", status: response.status });
  }
}

export const api = {
  register(body: RegisterRequest) {
    return request<User>("/v1/auth/register", { method: "POST", body: JSON.stringify(body) });
  },
  login(body: LoginRequest) {
    return request<LoginResponse>("/v1/auth/login", { method: "POST", body: JSON.stringify(body) });
  },
  logout(token: string) {
    return request<void>("/v1/auth/logout", { method: "POST" }, token);
  },
  listDevices(token: string) {
    return request<{ items: Device[]; nextCursor: string }>("/v1/devices?pageSize=50", {}, token);
  },
  createDevice(token: string, body: CreateDeviceRequest) {
    return request<Device>("/v1/devices", { method: "POST", body: JSON.stringify(body) }, token);
  },
  listDeviceDiagnosticCapabilities(token: string, deviceId: string) {
    return request<DeviceDiagnosticCapabilityList>(`/v1/devices/${encodeURIComponent(deviceId)}/diagnostic-capabilities`, {}, token);
  },
  createDiagnosticSession(token: string, deviceId: string) {
    return request<DiagnosticSession>(
      "/v1/diagnostic-sessions",
      { method: "POST", body: JSON.stringify({ deviceId }) },
      token,
    );
  },
  getDiagnosticSessionHistory(token: string, sessionId: string, afterSequence?: number) {
    const query = afterSequence && afterSequence > 0 ? `?afterSequence=${afterSequence}` : "";
    return request<DiagnosticSessionHistory>(`/v1/diagnostic-sessions/${sessionId}${query}`, {}, token);
  },
  sendDiagnosticMessage(token: string, sessionId: string, content: string, attachmentIds: string[] = [], key = newIdempotencyKey()) {
    return request<DiagnosticResult>(
      `/v1/diagnostic-sessions/${sessionId}/messages`,
      {
        method: "POST",
        headers: { "Idempotency-Key": key },
        body: JSON.stringify({ content, ...(attachmentIds.length > 0 ? { attachmentIds } : {}) }),
      },
      token,
    );
  },
  listDiagnosticSessionAttachments(token: string, sessionId: string, options: AttachmentListOptions = {}) {
    const params = new URLSearchParams({ pageSize: String(options.pageSize ?? 20) });
    if (options.cursor) params.set("cursor", options.cursor);
    return request<DiagnosticAttachmentList>(`/v1/diagnostic-sessions/${encodeURIComponent(sessionId)}/attachments?${params.toString()}`, {}, token);
  },
  uploadDiagnosticSessionAttachment(token: string, sessionId: string, file: File, key = newIdempotencyKey()) {
    const body = new FormData();
    body.set("file", file);
    return request<DiagnosticAttachment>(
      `/v1/diagnostic-sessions/${encodeURIComponent(sessionId)}/attachments`,
      { method: "POST", headers: { "Idempotency-Key": key }, body },
      token,
    );
  },
  getDiagnosticAttachment(token: string, attachmentId: string) {
    return request<DiagnosticAttachment>(`/v1/diagnostic-attachments/${encodeURIComponent(attachmentId)}`, {}, token);
  },
  downloadDiagnosticAttachment(token: string, attachmentId: string) {
    return request<DiagnosticAttachmentDownload>(`/v1/diagnostic-attachments/${encodeURIComponent(attachmentId)}/download`, {}, token);
  },
  submitDiagnosticOutcome(token: string, messageId: string, outcome: DiagnosticOutcome) {
    return request<DiagnosticOutcomeFeedback>(
      `/v1/diagnostic-messages/${encodeURIComponent(messageId)}/outcome`,
      { method: "PUT", body: JSON.stringify({ outcome }) },
      token,
    );
  },
  listWorkOrders(token: string, options: WorkOrderListOptions = {}) {
    const params = new URLSearchParams({ pageSize: String(options.pageSize ?? 50) });
    if (options.cursor) params.set("cursor", options.cursor);
    if (options.queue && options.queue !== "all") params.set("queue", options.queue);
    if (options.status) params.set("status", options.status);
    if (options.priority) params.set("priority", options.priority);
    if (options.sort) params.set("sort", options.sort);
    if (options.assigneeId) params.set("assigneeId", options.assigneeId);
    return request<WorkOrderList>(`/v1/work-orders?${params.toString()}`, {}, token);
  },
  listWorkOrderCollaborators(token: string) {
    return request<{ items: WorkOrderCollaborator[] }>("/v1/work-order-collaborators", {}, token);
  },
  assignWorkOrderTechnician(token: string, workOrderId: string, technicianId: string, key = newIdempotencyKey()) {
    return request<WorkOrder>(
      `/v1/work-orders/${workOrderId}/assignment`,
      { method: "PUT", headers: { "Idempotency-Key": key }, body: JSON.stringify({ technicianId }) },
      token,
    );
  },
  listWorkOrderComments(token: string, workOrderId: string) {
    return request<WorkOrderComment[]>(`/v1/work-orders/${workOrderId}/comments`, {}, token);
  },
  createWorkOrderComment(token: string, workOrderId: string, visibility: "customer" | "internal", body: string, key = newIdempotencyKey()) {
    return request<WorkOrderComment>(
      `/v1/work-orders/${workOrderId}/comments`,
      { method: "POST", headers: { "Idempotency-Key": key }, body: JSON.stringify({ visibility, body }) },
      token,
    );
  },
  getWorkOrderRepairResult(token: string, workOrderId: string) {
    return request<WorkOrderRepairResult>(`/v1/work-orders/${workOrderId}/repair-result`, {}, token);
  },
  saveWorkOrderRepairResult(
    token: string,
    workOrderId: string,
    body: { actualFault: string; resolution: string; verification: string; partsUsed?: string },
    key = newIdempotencyKey(),
  ) {
    return request<WorkOrderRepairResult>(
      `/v1/work-orders/${workOrderId}/repair-result`,
      { method: "PUT", headers: { "Idempotency-Key": key }, body: JSON.stringify(body) },
      token,
    );
  },
  confirmWorkOrder(token: string, draft: WorkOrderDraft, confirmationToken: string, key = newIdempotencyKey()) {
    return request<WorkOrder>(
      `/v1/work-orders/${draft.draftId}/confirm`,
      {
        method: "POST",
        headers: { "Idempotency-Key": key },
        body: JSON.stringify({ draftHash: draft.draftHash, confirmationToken }),
      },
      token,
    );
  },
  listWorkOrderEvents(token: string, workOrderId: string, afterSequence = 0, limit = 50) {
    const params = new URLSearchParams({ limit: String(limit) });
    if (afterSequence > 0) params.set("afterSequence", String(afterSequence));
    return request<WorkOrderEventPage>(`/v1/work-orders/${workOrderId}/events?${params.toString()}`, {}, token);
  },
  listWorkOrderAttachments(token: string, workOrderId: string, options: AttachmentListOptions = {}) {
    const params = new URLSearchParams({ pageSize: String(options.pageSize ?? 20) });
    if (options.cursor) params.set("cursor", options.cursor);
    return request<DiagnosticAttachmentList>(`/v1/work-orders/${encodeURIComponent(workOrderId)}/attachments?${params.toString()}`, {}, token);
  },
  uploadWorkOrderAttachment(token: string, workOrderId: string, file: File, key = newIdempotencyKey()) {
    const body = new FormData();
    body.set("file", file);
    return request<DiagnosticAttachment>(
      `/v1/work-orders/${encodeURIComponent(workOrderId)}/attachments`,
      { method: "POST", headers: { "Idempotency-Key": key }, body },
      token,
    );
  },
  transitionWorkOrder(token: string, workOrderId: string, toStatus: WorkOrder["status"], note = "", key = newIdempotencyKey()) {
    return request<WorkOrder>(
      `/v1/work-orders/${workOrderId}/transition`,
      {
        method: "POST",
        headers: { "Idempotency-Key": key },
        body: JSON.stringify({ toStatus, ...(note.trim() ? { note: note.trim() } : {}) }),
      },
      token,
    );
  },
  getQualityOverview(token: string) {
    return request<QualityOverview>("/v1/quality/overview", {}, token);
  },
  getDiagnosticOutcomeSummary(token: string) {
    return request<DiagnosticOutcomeSummary>("/v1/quality/diagnostic-outcomes", {}, token);
  },
  getWorkOrderRepairSummary(token: string) {
    return request<WorkOrderRepairSummary>("/v1/quality/repair-results", {}, token);
  },
  getQualityReleaseProvenance(token: string) {
    return request<CapabilityReleaseOverview>("/v1/quality/release-provenance", {}, token);
  },
  listKnowledgeSources(token: string, options: { reviewStatus?: KnowledgeSource["reviewStatus"]; cursor?: string; pageSize?: number } = {}) {
    const query = new URLSearchParams({ pageSize: String(options.pageSize ?? 20) });
    if (options.reviewStatus) query.set("reviewStatus", options.reviewStatus);
    if (options.cursor) query.set("cursor", options.cursor);
    return request<KnowledgeSourceList>(`/v1/knowledge/sources?${query.toString()}`, {}, token);
  },
  getKnowledgeSource(token: string, sourceId: string) {
    return request<KnowledgeSource>(`/v1/knowledge/sources/${encodeURIComponent(sourceId)}`, {}, token);
  },
  createKnowledgeSource(token: string, manifest: KnowledgeSourceManifest, file: File, key = newIdempotencyKey()) {
    const body = new FormData();
    body.set("manifest", JSON.stringify(manifest));
    body.set("file", file);
    return request<KnowledgeRevision>(
      "/v1/knowledge/sources",
      { method: "POST", headers: { "Idempotency-Key": key }, body },
      token,
    );
  },
  retryKnowledgeRevision(token: string, revisionId: string, key = newIdempotencyKey()) {
    return request<KnowledgeRevision>(
      `/v1/knowledge/revisions/${encodeURIComponent(revisionId)}/retry`,
      { method: "POST", headers: { "Idempotency-Key": key } },
      token,
    );
  },
  revokeKnowledgeRevision(token: string, revisionId: string, key = newIdempotencyKey()) {
    return request<KnowledgeRevision>(
      `/v1/knowledge/revisions/${encodeURIComponent(revisionId)}/revoke`,
      { method: "POST", headers: { "Idempotency-Key": key } },
      token,
    );
  },
  listAdminTasks(token: string, options: AdminTaskListOptions = {}) {
    const params = new URLSearchParams({ pageSize: String(options.pageSize ?? 20) });
    if (options.kind) params.set("kind", options.kind);
    if (options.state) params.set("state", options.state);
    if (typeof options.beforeId === "number") params.set("beforeId", String(options.beforeId));
    return request<AdminTaskList>(`/v1/admin/tasks?${params.toString()}`, {}, token);
  },
  getAdminTask(token: string, taskId: number) {
    return request<AdminTask>(`/v1/admin/tasks/${taskId}`, {}, token);
  },
  retryAdminTask(token: string, taskId: number, key = newIdempotencyKey()) {
    return request<AdminTask>(
      `/v1/admin/tasks/${taskId}/retry`,
      { method: "POST", headers: { "Idempotency-Key": key } },
      token,
    );
  },
};

export interface DraftApproval {
  draft: WorkOrderDraft;
  confirmationToken: string;
}

export function extractDraftApproval(result: DiagnosticResult): DraftApproval | undefined {
  const draft = result.workOrderDraft;
  if (!draft || !draft.confirmationRequired || !draft.oneTimeConfirmationToken) {
    return undefined;
  }
  return { draft, confirmationToken: draft.oneTimeConfirmationToken };
}

export function sanitizeDiagnosticResult(result: DiagnosticResult): DiagnosticResult {
  if (!result.workOrderDraft) {
    return result;
  }
  const { oneTimeConfirmationToken: _discarded, ...safeDraft } = result.workOrderDraft;
  return { ...result, workOrderDraft: safeDraft };
}

export function displayApiError(error: unknown): string {
  if (!(error instanceof ApiError)) {
    return "请求失败，请稍后重试";
  }
  switch (error.code) {
    case "unauthorized":
      return "登录已失效，请重新登录";
    case "forbidden":
      return "当前账号没有执行该操作的权限";
    case "not_found":
      return "目标记录不存在或已不可见";
    case "dependency_unavailable":
      return "诊断依赖暂不可用，当前结果应转人工处理";
    case "conflict":
      return "请求与当前状态冲突，请刷新后重试";
    case "validation_error":
      return error.message || "提交内容不符合要求";
    case "rate_limited":
      return error.retryAfter && error.retryAfter > 0
        ? `请求过于频繁，请在 ${Math.ceil(error.retryAfter)} 秒后重试`
        : "请求过于频繁，请稍后再试";
    default:
      return error.message || "请求失败，请稍后重试";
  }
}
