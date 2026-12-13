import { describe, expect, it } from "vitest";
import type { AgentEvent, RunEvent } from "../api/types";
import { buildSteps, formatCost, formatTokens, liveToRunEvent, mergeRunEvents, summarizeTools } from "./runEvents";

let seq = 0;
const ev = (payload: AgentEvent): RunEvent => ({ run_id: 1, seq: ++seq, type: payload.kind, payload, at: 0 });

describe("buildSteps", () => {
  it("folds tool calls, pairs outputs, and drops other events", () => {
    seq = 0;
    const steps = buildSteps([
      ev({ kind: "init", model: "m1", skills: ["factory-implementer"] }),
      ev({ kind: "text", text: "Reading the code." }),
      ev({ kind: "tool", tool: "Read", text: "src/a.ts" }),
      ev({ kind: "tool_out", tool: "Read", text: "contents" }),
      ev({ kind: "tool", tool: "Read", text: "src/b.ts" }),
      ev({ kind: "tool", tool: "Bash", text: "npm test" }),
      ev({ kind: "tool_out", tool: "Bash", text: "ok" }),
      ev({ kind: "other", raw: { big: "json" } }),
      ev({ kind: "stderr", text: "warn 1" }),
      ev({ kind: "stderr", text: "warn 2" }),
      ev({ kind: "text", text: "  " }),
      ev({ kind: "result", result: { ok: true, cost_usd: 0.1234, num_turns: 7, text: "Done" } }),
    ]);
    expect(steps.map((s) => s.kind)).toEqual(["init", "text", "tools", "stderr", "result"]);
    const tools = steps[2];
    if (tools.kind !== "tools") throw new Error("expected tools");
    expect(tools.calls).toEqual([
      { seq: 3, tool: "Read", input: "src/a.ts", output: "contents" },
      { seq: 5, tool: "Read", input: "src/b.ts", output: undefined },
      { seq: 6, tool: "Bash", input: "npm test", output: "ok" },
    ]);
    expect(summarizeTools(tools.calls)).toBe("Read ×2, Bash");
    const stderr = steps[3];
    expect(stderr.kind === "stderr" && stderr.lines).toEqual(["warn 1", "warn 2"]);
    expect(steps[4]).toMatchObject({ kind: "result", ok: true, costUsd: 0.1234, turns: 7, text: "Done" });
  });

  it("reports failure flags", () => {
    const [r] = buildSteps([ev({ kind: "result", result: { ok: false, error: "boom", cancelled: true, rate_limited: true } })]);
    expect(r).toMatchObject({ kind: "result", ok: false, error: "boom", flags: ["cancelled", "rate limited"] });
  });

  it("turns rate limits into notices", () => {
    const [n] = buildSteps([ev({ kind: "rate_limit", text: "slow down" })]);
    expect(n).toMatchObject({ kind: "notice", level: "warn", text: "slow down" });
  });
});

describe("mergeRunEvents", () => {
  it("dedupes by seq and keeps order", () => {
    const a = liveToRunEvent({ run_id: 1, card_id: 2, seq: 2, event: { kind: "text", text: "b" } }, 5);
    const b = liveToRunEvent({ run_id: 1, card_id: 2, seq: 1, event: { kind: "text", text: "a" } }, 5);
    const merged = mergeRunEvents([a], [b, a]);
    expect(merged.map((e) => e.seq)).toEqual([1, 2]);
    expect(merged[0]).toMatchObject({ type: "text", at: 5 });
  });

  it("appends events past the end and returns the list unchanged for nothing new", () => {
    const mk = (s: number) => liveToRunEvent({ run_id: 1, card_id: 2, seq: s, event: { kind: "text", text: "x" } }, 0);
    const list = [mk(1), mk(2)];
    expect(mergeRunEvents(list, [mk(3), mk(4)]).map((e) => e.seq)).toEqual([1, 2, 3, 4]);
    expect(mergeRunEvents([], [mk(1)]).map((e) => e.seq)).toEqual([1]);
    expect(mergeRunEvents(list, [mk(4), mk(3)]).map((e) => e.seq)).toEqual([1, 2, 3, 4]);
    expect(mergeRunEvents(list, [])).toBe(list);
    expect(mergeRunEvents(list, [mk(2)])).toBe(list);
  });
});

describe("formatCost", () => {
  it("formats small and normal amounts", () => {
    expect(formatCost(undefined)).toBe("");
    expect(formatCost(0.0042)).toBe("$0.0042");
    expect(formatCost(1.5)).toBe("$1.50");
  });
});

describe("formatTokens", () => {
  it("leaves runs without token counts blank and compacts the rest", () => {
    expect(formatTokens(0)).toBe("");
    expect(formatTokens(950)).toBe("950");
    expect(formatTokens(9487)).toBe("9.5k");
    expect(formatTokens(22664)).toBe("23k");
    expect(formatTokens(4_300_000)).toBe("4.3M");
  });
});
