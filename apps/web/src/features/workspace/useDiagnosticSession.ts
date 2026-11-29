import { useEffect, useMemo, useRef, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { api, displayApiError, extractDraftApproval, newIdempotencyKey, sanitizeDiagnosticResult, type ApiError, type DiagnosticOutcome, type DiagnosticResult, type DraftApproval } from "../../api/client";
import { streamDiagnosis } from "../../api/diagnosis-stream";

export type DiagnosisStreamState = "idle" | "connected" | "fallback";

export function useDiagnosticSession({ token, deviceId }: { token: string; deviceId: string }) {
  const queryClient = useQueryClient();
  const [sessionId, setSessionId] = useState("");
  const [latestResult, setLatestResult] = useState<DiagnosticResult>();
  const [latestOutcome, setLatestOutcome] = useState<DiagnosticOutcome>();
  const [draftApproval, setDraftApproval] = useState<DraftApproval>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState<"diagnosis" | "confirm" | "">("");
  const [streamState, setStreamState] = useState<DiagnosisStreamState>("idle");
  const lastSequenceRef = useRef(0);
  const pendingMessageRef = useRef<{ intent: string; key: string } | undefined>(undefined);
  const pendingConfirmationRef = useRef<{ intent: string; key: string } | undefined>(undefined);
  const historyQuery = useQuery({
    queryKey: ["diagnostic-history", sessionId],
    queryFn: () => api.getDiagnosticSessionHistory(token, sessionId),
    enabled: Boolean(sessionId),
    refetchInterval: streamState === "fallback" ? 3_000 : false,
  });
  const historyMessage = useMemo(
    () => [...(historyQuery.data?.messages ?? [])].reverse().find((message) => message.result),
    [historyQuery.data],
  );
  const historyResult = historyMessage?.result;
  const visibleResult = latestResult ?? historyResult;
  const visibleMessageId = latestResult?.messageId ?? historyResult?.messageId ?? historyMessage?.id;
  const visibleOutcome = latestOutcome ?? historyMessage?.outcome?.outcome;
  const visibleDraft = draftApproval?.draft ?? visibleResult?.workOrderDraft ?? historyQuery.data?.currentDraft;
  const followUpQuestions = useMemo(() => {
    const values = visibleResult?.nextQuestions?.length ? visibleResult.nextQuestions : visibleResult?.missingInformation?.length ? visibleResult.missingInformation : visibleResult?.uncertainty ?? [];
    return [...new Set(values)].slice(0, 5);
  }, [visibleResult]);

  useEffect(() => {
    if (!sessionId) return;
    const controller = new AbortController();
    let stopped = false;
    let attempts = 0;
    async function connect() {
      while (!stopped && attempts < 3) {
        try {
          setStreamState("connected");
          await streamDiagnosis(token, sessionId, {
            lastEventId: lastSequenceRef.current,
            signal: controller.signal,
            onEvent: (event) => {
              if (!event.message?.result) return;
              lastSequenceRef.current = Math.max(lastSequenceRef.current, event.message.sequence);
              setLatestResult(sanitizeDiagnosticResult(event.message.result));
              setLatestOutcome(event.message.outcome?.outcome);
              void queryClient.invalidateQueries({ queryKey: ["diagnostic-history", sessionId] });
            },
          });
          if (!stopped) setStreamState("fallback");
          return;
        } catch (streamError) {
          if (controller.signal.aborted || stopped) return;
          attempts += 1;
          if (attempts >= 3) {
            setStreamState("fallback");
            return;
          }
          await new Promise((resolve) => window.setTimeout(resolve, 500));
          if (streamError instanceof Error && streamError.name === "AbortError") return;
        }
      }
    }
    void connect();
    return () => {
      stopped = true;
      controller.abort();
    };
  }, [queryClient, sessionId, token]);

  function reset() {
    setSessionId("");
    setLatestResult(undefined);
    setLatestOutcome(undefined);
    setDraftApproval(undefined);
    setError("");
    setStreamState("idle");
    lastSequenceRef.current = 0;
  }

  async function send(content: string, attachmentIds: string[] = []) {
    if (!deviceId || !content.trim()) return false;
    setBusy("diagnosis");
    setError("");
    setLatestResult(undefined);
    setLatestOutcome(undefined);
    setDraftApproval(undefined);
    try {
      let activeSessionId = sessionId;
      if (!activeSessionId) {
        const session = await api.createDiagnosticSession(token, deviceId);
        activeSessionId = session.id;
        setSessionId(activeSessionId);
      }
      const normalizedAttachments = [...attachmentIds].sort();
      const intent = `${activeSessionId}\u0000${content.trim()}\u0000${normalizedAttachments.join(",")}`;
      if (pendingMessageRef.current?.intent !== intent) pendingMessageRef.current = { intent, key: newIdempotencyKey() };
      const result = await api.sendDiagnosticMessage(token, activeSessionId, content.trim(), normalizedAttachments, pendingMessageRef.current.key);
      pendingMessageRef.current = undefined;
      setDraftApproval(extractDraftApproval(result));
      setLatestResult(sanitizeDiagnosticResult(result));
      await queryClient.invalidateQueries({ queryKey: ["diagnostic-history", activeSessionId] });
      return true;
    } catch (requestError) {
      setError(displayApiError(requestError));
      return false;
    } finally {
      setBusy("");
    }
  }

  async function submitOutcome(value: DiagnosticOutcome) {
    if (!visibleMessageId) return;
    setError("");
    try {
      const feedback = await api.submitDiagnosticOutcome(token, visibleMessageId, value);
      setLatestOutcome(feedback.outcome);
      if (sessionId) await queryClient.invalidateQueries({ queryKey: ["diagnostic-history", sessionId] });
    } catch (requestError) {
      setError(displayApiError(requestError));
    }
  }

  async function confirmDraft() {
    if (!draftApproval) return;
    setBusy("confirm");
    setError("");
    try {
      const intent = `${draftApproval.draft.draftId}\u0000${draftApproval.draft.draftHash}`;
      if (pendingConfirmationRef.current?.intent !== intent) pendingConfirmationRef.current = { intent, key: newIdempotencyKey() };
      await api.confirmWorkOrder(token, draftApproval.draft, draftApproval.confirmationToken, pendingConfirmationRef.current.key);
      pendingConfirmationRef.current = undefined;
      setDraftApproval(undefined);
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: ["work-orders"] }),
        queryClient.invalidateQueries({ queryKey: ["diagnostic-history", sessionId] }),
      ]);
    } catch (requestError) {
      setError(displayApiError(requestError));
      if ((requestError as ApiError).code === "conflict") {
        await queryClient.invalidateQueries({ queryKey: ["work-orders"] });
      }
    } finally {
      setBusy("");
    }
  }

  return {
    error,
    followUpQuestions,
    isConfirming: busy === "confirm",
    isSending: busy === "diagnosis",
    reset,
    send,
    sessionId,
    streamState,
    submitOutcome,
    confirmDraft,
    visibleDraft,
    visibleMessageId,
    visibleOutcome,
    visibleResult,
  };
}
