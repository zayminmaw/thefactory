import type { AgentEvent, LiveRunEvent, RunEvent } from "../api/types";

/** One readable step of a run log. Raw JSON is never part of a step. */
export type Step =
  | { kind: "init"; seq: number; model?: string; skills: string[] }
  | { kind: "text"; seq: number; text: string }
  | { kind: "tools"; seq: number; calls: ToolCall[] }
  | { kind: "notice"; seq: number; level: "info" | "warn"; text: string }
  | { kind: "stderr"; seq: number; lines: string[] }
  | {
      kind: "result";
      seq: number;
      ok: boolean;
      text?: string;
      error?: string;
      costUsd?: number;
      turns?: number;
      flags: string[];
    };

export interface ToolCall {
  seq: number;
  tool: string;
  input?: string;
  output?: string;
}

/** Converts a live run.event payload into the RunEvent shape the history endpoint returns. */
export function liveToRunEvent(e: LiveRunEvent, at = Date.now()): RunEvent {
  return { run_id: e.run_id, seq: e.seq, type: e.event.kind, payload: e.event, at };
}

/** Adds events to a sorted list, dropping duplicates by seq. */
export function mergeRunEvents(list: RunEvent[], incoming: RunEvent[]): RunEvent[] {
  if (!incoming.length) return list;
  // Fast path: the common live case appends strictly ascending events past the end.
  let prev = list.length ? list[list.length - 1].seq : -Infinity;
  let appendOnly = true;
  for (const e of incoming) {
    if (e.seq <= prev) {
      appendOnly = false;
      break;
    }
    prev = e.seq;
  }
  if (appendOnly) return list.concat(incoming);
  const seen = new Set(list.map((e) => e.seq));
  const add = incoming.filter((e) => !seen.has(e.seq));
  if (!add.length) return list;
  return [...list, ...add].sort((a, b) => a.seq - b.seq);
}

function formatTime(ms: number): string {
  return new Date(ms).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
}

/**
 * Groups raw events into readable steps:
 * consecutive tool calls (with their outputs) fold into one "tools" step,
 * consecutive stderr lines fold into one block, "other" events are dropped.
 */
export function buildSteps(events: RunEvent[]): Step[] {
  const steps: Step[] = [];
  const last = () => steps[steps.length - 1];

  for (const ev of events) {
    const p: AgentEvent = ev.payload ?? { kind: "other" };
    const kind = p.kind ?? ev.type;
    switch (kind) {
      case "init":
        steps.push({ kind: "init", seq: ev.seq, model: p.model || undefined, skills: p.skills ?? [] });
        break;
      case "text": {
        const text = (p.text ?? "").trim();
        if (text) steps.push({ kind: "text", seq: ev.seq, text });
        break;
      }
      case "tool": {
        const call: ToolCall = { seq: ev.seq, tool: p.tool || "tool", input: p.text || undefined };
        const l = last();
        if (l?.kind === "tools") l.calls.push(call);
        else steps.push({ kind: "tools", seq: ev.seq, calls: [call] });
        break;
      }
      case "tool_out": {
        const l = last();
        const out = p.text ?? "";
        if (l?.kind === "tools") {
          // Attach to the latest call with this tool name that has no output yet,
          // else the latest call without output.
          const open = [...l.calls].reverse();
          const target =
            open.find((c) => c.output === undefined && (!p.tool || c.tool === p.tool)) ??
            open.find((c) => c.output === undefined);
          if (target) target.output = out;
          else l.calls.push({ seq: ev.seq, tool: p.tool || "tool", output: out });
        } else {
          steps.push({ kind: "tools", seq: ev.seq, calls: [{ seq: ev.seq, tool: p.tool || "tool", output: out }] });
        }
        break;
      }
      case "rate_limit":
        steps.push({
          kind: "notice",
          seq: ev.seq,
          level: "warn",
          text: p.reset_at ? `Rate limited until ${formatTime(p.reset_at)}` : p.text || "Rate limited",
        });
        break;
      case "retry":
        steps.push({ kind: "notice", seq: ev.seq, level: "info", text: p.text ? `Retrying: ${p.text}` : "Retrying" });
        break;
      case "stderr": {
        const text = p.text ?? "";
        if (!text.trim()) break;
        const l = last();
        if (l?.kind === "stderr") l.lines.push(text);
        else steps.push({ kind: "stderr", seq: ev.seq, lines: [text] });
        break;
      }
      case "result": {
        const r = p.result ?? {};
        const flags: string[] = [];
        if (r.cancelled) flags.push("cancelled");
        if (r.turn_limit) flags.push("turn limit");
        if (r.rate_limited) flags.push("rate limited");
        steps.push({
          kind: "result",
          seq: ev.seq,
          ok: !!r.ok,
          text: r.text || p.text || undefined,
          error: r.error || undefined,
          costUsd: r.cost_usd,
          turns: r.num_turns ?? p.turn,
          flags,
        });
        break;
      }
      default:
        break; // "other": not shown
    }
  }
  return steps;
}

/** One-line summary of a folded tool group, e.g. "Read ×3, Edit, Bash". */
export function summarizeTools(calls: ToolCall[]): string {
  const counts = new Map<string, number>();
  for (const c of calls) counts.set(c.tool, (counts.get(c.tool) ?? 0) + 1);
  return [...counts].map(([t, n]) => (n > 1 ? `${t} ×${n}` : t)).join(", ");
}

/** Compact token count: 950, 12.3k, 4.1M. Empty for 0, which older runs report. */
export function formatTokens(n: number | undefined): string {
  if (!n) return "";
  if (n < 1000) return String(n);
  if (n < 1_000_000) return `${(n / 1000).toFixed(n < 10_000 ? 1 : 0)}k`;
  return `${(n / 1_000_000).toFixed(1)}M`;
}

export function formatCost(usd: number | undefined): string {
  if (usd === undefined || usd === null || Number.isNaN(usd)) return "";
  if (usd === 0) return "$0";
  return usd < 0.01 ? `$${usd.toFixed(4)}` : `$${usd.toFixed(2)}`;
}
