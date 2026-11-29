import { ApiError, reportUnauthorized, type WorkOrderEvent } from "./client";

type WorkOrderStreamEvent =
  | { event: "ready"; id?: undefined; workOrderEvent?: undefined }
  | { event: "work_order.event"; id: number; workOrderEvent: WorkOrderEvent }
  | { event: "done"; id?: undefined; workOrderEvent?: undefined }
  | { event: "error"; id?: undefined; workOrderEvent?: undefined };

function streamURL(workOrderId: string): string {
  const baseURL = (import.meta.env.VITE_API_BASE_URL ?? "/api").replace(/\/$/, "");
  return `${baseURL}/v1/realtime/work-orders?workOrderId=${encodeURIComponent(workOrderId)}`;
}

async function parseProblem(response: Response): Promise<{ code?: string; detail?: string; title?: string; traceId?: string }> {
  try {
    const body: unknown = await response.json();
    if (body && typeof body === "object") return body as { code?: string; detail?: string; title?: string; traceId?: string };
  } catch {
    // Fall through to a status-based error.
  }
  return {};
}

function parseWorkOrderEvent(raw: string): WorkOrderEvent {
  try {
    const value = JSON.parse(raw) as Partial<WorkOrderEvent>;
    if (!value.workOrderId || !value.type || !value.actorId || !value.createdAt || typeof value.sequence !== "number" || !Number.isInteger(value.sequence) || value.sequence < 1) {
      throw new Error("missing event fields");
    }
    return value as WorkOrderEvent;
  } catch {
    throw new ApiError("工单事件格式无效", { code: "protocol_error", status: 200 });
  }
}

export async function streamWorkOrderEvents(
  token: string,
  workOrderId: string,
  options: { lastEventId?: number; signal?: AbortSignal; onEvent: (event: WorkOrderStreamEvent) => void },
): Promise<void> {
  const headers = new Headers({ Accept: "text/event-stream", Authorization: `Bearer ${token}` });
  if (options.lastEventId && options.lastEventId > 0) headers.set("Last-Event-ID", String(options.lastEventId));

  let response: Response;
  try {
    response = await fetch(streamURL(workOrderId), { headers, signal: options.signal });
  } catch (error) {
    if (options.signal?.aborted) throw error;
    throw new ApiError(error instanceof Error ? error.message : "工单事件流连接失败", { code: "network_error", status: 0 });
  }
  if (!response.ok) {
    if (response.status === 401) {
      reportUnauthorized();
    }
    const problem = await parseProblem(response);
    throw new ApiError(problem.detail || problem.title || `工单事件流失败（${response.status}）`, {
      code: problem.code || (response.status === 401 ? "unauthorized" : response.status >= 500 ? "dependency_unavailable" : "protocol_error"),
      status: response.status,
      traceId: problem.traceId,
    });
  }
  if (!response.body) throw new ApiError("工单事件流没有响应正文", { code: "protocol_error", status: response.status });

  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  let eventName = "message";
  let eventId: number | undefined;
  let data: string[] = [];

  const dispatch = () => {
    if (data.length === 0) return;
    const raw = data.join("\n");
    if (eventName === "ready" || eventName === "done") {
      options.onEvent({ event: eventName });
    } else if (eventName === "work_order.event") {
      if (!eventId) throw new ApiError("工单事件缺少序列", { code: "protocol_error", status: 200 });
      options.onEvent({ event: eventName, id: eventId, workOrderEvent: parseWorkOrderEvent(raw) });
    } else if (eventName === "error") {
      let code = "protocol_error";
      try {
        const value = JSON.parse(raw) as { code?: string };
        if (value.code) code = value.code;
      } catch {
        // Keep protocol_error for malformed error envelopes.
      }
      throw new ApiError("工单事件流返回依赖错误", { code, status: 503 });
    } else {
      throw new ApiError("工单事件流包含未知事件", { code: "protocol_error", status: 200 });
    }
    eventName = "message";
    eventId = undefined;
    data = [];
  };

  while (true) {
    const { done, value } = await reader.read();
    buffer += decoder.decode(value ?? new Uint8Array(), { stream: !done });
    const lines = buffer.split(/\r?\n/);
    buffer = lines.pop() ?? "";
    for (const line of lines) {
      if (line === "") dispatch();
      else if (line.startsWith(":")) continue;
      else if (line.startsWith("event:")) eventName = line.slice(6).trim();
      else if (line.startsWith("id:")) {
        const parsed = Number(line.slice(3).trim());
        if (!Number.isInteger(parsed) || parsed < 1) throw new ApiError("工单事件序列无效", { code: "protocol_error", status: 200 });
        eventId = parsed;
      } else if (line.startsWith("data:")) data.push(line.slice(5).trimStart());
      else if (line.startsWith("retry:")) continue;
      else throw new ApiError("工单事件流格式无效", { code: "protocol_error", status: 200 });
    }
    if (done) {
      if (buffer.trim() !== "") {
        buffer += "\n";
        const finalLines = buffer.split(/\r?\n/);
        buffer = "";
        for (const line of finalLines) {
          if (line === "") dispatch();
          else if (line.startsWith("data:")) data.push(line.slice(5).trimStart());
        }
      }
      dispatch();
      return;
    }
  }
}
