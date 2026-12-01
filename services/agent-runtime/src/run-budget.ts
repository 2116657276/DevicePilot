export const MAX_RUN_BUDGET_MS = 30_000;
export const MAX_REAL_MCP_CALLS = 8;
export const MAX_TOOL_TURNS = 8;
export const MAX_OBSERVATION_CHARACTERS = 12_000;
export const FINAL_SYNTHESIS_RESERVE_MS = 11_000;
export const CLEANUP_GRACE_MS = 250;

type Clock = () => number;
const monotonicNow: Clock = () => performance.now();

/** A monotonic run deadline shared by the HTTP handler, Pi and MCP calls. */
export class RunBudget {
  readonly #deadlineMs: number;
  readonly #clock: Clock;
  #toolCalls = 0;
  #toolTurns = 0;
  #observationCharacters = 0;

  constructor(totalMs: number, clock: Clock = monotonicNow) {
    if (!Number.isInteger(totalMs) || totalMs < 1 || totalMs > MAX_RUN_BUDGET_MS) {
      throw new Error(`run budget must be between 1 and ${MAX_RUN_BUDGET_MS}ms`);
    }
    this.#clock = clock;
    this.#deadlineMs = clock() + totalMs;
  }

  remainingMs(): number {
    return Math.max(0, this.#deadlineMs - this.#clock());
  }

  /** Time that a tool may use without consuming the final structured-output reserve. */
  toolRequestTimeoutMs(): number {
    return Math.max(0, this.remainingMs() - FINAL_SYNTHESIS_RESERVE_MS);
  }

  /** A model request always receives the current remaining time, never a fresh timeout. */
  modelRequestTimeoutMs(): number {
    return this.remainingMs();
  }

  canStartFinalSynthesis(): boolean {
    return this.remainingMs() >= FINAL_SYNTHESIS_RESERVE_MS;
  }

  /** Commit an attempted real MCP call immediately before transport dispatch. */
  commitToolCall(): boolean {
    if (this.#toolCalls >= MAX_REAL_MCP_CALLS || this.toolRequestTimeoutMs() < 1) return false;
    this.#toolCalls += 1;
    return true;
  }

  reserveToolTurn(): boolean {
    if (this.#toolTurns >= MAX_TOOL_TURNS || this.toolRequestTimeoutMs() < 1) return false;
    this.#toolTurns += 1;
    return true;
  }

  recordObservation(characters: number): boolean {
    if (!Number.isInteger(characters) || characters < 0 || this.#observationCharacters + characters > MAX_OBSERVATION_CHARACTERS) return false;
    this.#observationCharacters += characters;
    return true;
  }

  get toolCalls(): number { return this.#toolCalls; }
  get toolTurns(): number { return this.#toolTurns; }
  get observationCharacters(): number { return this.#observationCharacters; }
}

/** Best-effort resource cleanup must never prolong or replace the primary result. */
export async function cleanupWithin(action: () => void | Promise<void>, timeoutMs = CLEANUP_GRACE_MS): Promise<void> {
  const cleanup = Promise.resolve().then(action).catch(() => undefined);
  if (timeoutMs <= 0) {
    void cleanup;
    return;
  }
  let timer: ReturnType<typeof setTimeout> | undefined;
  await Promise.race([
    cleanup,
    new Promise<void>((resolve) => { timer = setTimeout(resolve, timeoutMs); }),
  ]);
  if (timer !== undefined) clearTimeout(timer);
}
