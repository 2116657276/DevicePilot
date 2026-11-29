import { ApiError, reportUnauthorized, type DiagnosticMessage } from "./client";

type StreamEvent = {
  event: "ready" | "diagnosis.message";
  id?: number;
  message?: DiagnosticMessage;
};

function streamURL(sessionId: string): string {
  const baseURL = (import.meta.env.VITE_API_BASE_URL ?? "/api").replace(/\/$/, "");
  return `${baseURL}/v1/realtime/diagnosis?sessionId=${encodeURIComponent(sessionId)}`;
}

async function parseProblem(response: Response): Promise<{ code?: string; detail?: string; title?: string; traceId?: string }> {
  try {
    const body: unknown = await response.json();
    if (body && typeof body === "object") {
      return body as { code?: string; detail?: string; title?: string; traceId?: string };
    }
  } catch {
    // Fall through to a status-based error.
  }
  return {};
}

export async function streamDiagnosis(
  token: string,
  sessionId: string,
  options: { lastEventId?: number; signal?: AbortSignal; onEvent: (event: StreamEvent) => void },
): Promise<void> {
  const headers = new Headers({ Accept: "text/event-stream", Authorization: `Bearer ${token}` });
  if (options.lastEventId && options.lastEventId > 0) {
    headers.set("Last-Event-ID", String(options.lastEventId));
  }

  let response: Response;
  try {
    response = await fetch(streamURL(sessionId), { headers, signal: options.signal });
  } catch (error) {
    if (options.signal?.aborted) {
      throw error;
    }
    throw new ApiError(error instanceof Error ? error.message : "诊断流连接失败", { code: "network_error", status: 0 });
  }

  if (!response.ok) {
    if (response.status === 401) {
      reportUnauthorized();
    }
    const problem = await parseProblem(response);
    throw new ApiError(problem.detail || problem.title || `诊断流失败（${response.status}）`, {
      code: problem.code || (response.status === 401 ? "unauthorized" : response.status >= 500 ? "dependency_unavailable" : "protocol_error"),
      status: response.status,
      traceId: problem.traceId,
    });
  }
  if (!response.body) {
    throw new ApiError("诊断流没有响应正文", { code: "protocol_error", status: response.status });
  }

  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  let eventName = "message";
  let eventId: number | undefined;
  let data: string[] = [];

  const dispatch = () => {
    if (data.length === 0) return;
    const event = eventName === "ready" || eventName === "diagnosis.message" ? eventName : undefined;
    if (!event) {
      throw new ApiError("诊断流包含未知事件", { code: "protocol_error", status: 200 });
    }
    const raw = data.join("\n");
    if (event === "ready") {
      options.onEvent({ event });
    } else {
      try {
        const message = JSON.parse(raw) as DiagnosticMessage;
        if (!message.id || !message.sessionId || !message.sequence || !message.result) {
          throw new Error("missing message fields");
        }
        options.onEvent({ event, id: eventId, message });
      } catch {
        throw new ApiError("诊断流消息格式无效", { code: "protocol_error", status: 200 });
      }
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
      if (line === "") {
        dispatch();
      } else if (line.startsWith("event:")) {
        eventName = line.slice(6).trim();
      } else if (line.startsWith("id:")) {
        const parsed = Number(line.slice(3).trim());
        if (!Number.isInteger(parsed) || parsed < 1) {
          throw new ApiError("诊断流事件 ID 无效", { code: "protocol_error", status: 200 });
        }
        eventId = parsed;
      } else if (line.startsWith("data:")) {
        data.push(line.slice(5).trimStart());
      }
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
