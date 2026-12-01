import { describe, expect, it, vi } from "vitest";

import { FINAL_SYNTHESIS_RESERVE_MS, RunBudget } from "../src/run-budget.js";

describe("RunBudget", () => {
  it("reserves eleven seconds for final synthesis from one shared deadline", () => {
    let now = 1_000;
    const budget = new RunBudget(30_000, () => now);

    expect(budget.remainingMs()).toBe(30_000);
    expect(budget.toolRequestTimeoutMs()).toBe(19_000);
    expect(budget.canStartFinalSynthesis()).toBe(true);

    now += 19_000;
    expect(budget.remainingMs()).toBe(FINAL_SYNTHESIS_RESERVE_MS);
    expect(budget.toolRequestTimeoutMs()).toBe(0);
    expect(budget.canStartFinalSynthesis()).toBe(true);

    now += 1;
    expect(budget.canStartFinalSynthesis()).toBe(false);
  });

  it("never resets the original deadline after time has elapsed", () => {
    let now = 5_000;
    const budget = new RunBudget(30_000, () => now);

    now = 12_500;
    expect(budget.modelRequestTimeoutMs()).toBe(22_500);
    now = 38_000;
    expect(budget.modelRequestTimeoutMs()).toBe(0);
  });

  it("refuses calls, turns and observations beyond the shared run limits", () => {
    const budget = new RunBudget(30_000, () => 0);

    for (let call = 0; call < 8; call += 1) expect(budget.commitToolCall()).toBe(true);
    expect(budget.commitToolCall()).toBe(false);
    for (let turn = 0; turn < 8; turn += 1) expect(budget.reserveToolTurn()).toBe(true);
    expect(budget.reserveToolTurn()).toBe(false);
    expect(budget.recordObservation(11_999)).toBe(true);
    expect(budget.recordObservation(1)).toBe(true);
    expect(budget.recordObservation(1)).toBe(false);
  });

  it("uses a monotonic default clock when the wall clock moves backwards", () => {
    const wallClock = vi.spyOn(Date, "now");
    wallClock.mockReturnValueOnce(50_000).mockReturnValue(1);
    try {
      const budget = new RunBudget(30_000);
      expect(budget.remainingMs()).toBeLessThanOrEqual(30_000);
    } finally {
      wallClock.mockRestore();
    }
  });
});
