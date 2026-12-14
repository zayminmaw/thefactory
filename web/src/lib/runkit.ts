import type { RunKit, RunKitLine, RunKitLogs } from "../api/types";

/** Lines kept per log in the browser (the server keeps 5000 per service too). */
export const MAX_CLIENT_LINES = 5000;

/**
 * Appends a runkit.log event to a loaded log. Returns "refetch" when the
 * event cannot be applied safely (another run, or lines were skipped), and
 * undefined when the log was never loaded (it fetches in full when opened).
 */
export function mergeKitLines(old: RunKitLogs | undefined, live: RunKitLogs): RunKitLogs | undefined | "refetch" {
  if (!old) return undefined;
  if (!live.lines?.length) return old;
  if (old.run_id !== live.run_id) return "refetch";
  const have = old.lines ?? [];
  const last = have.length ? have[have.length - 1].seq : 0;
  const fresh = live.lines.filter((l) => l.seq > last);
  if (fresh.length === 0) return old;
  if (fresh[0].seq !== last + 1) return "refetch";
  const lines = [...have, ...fresh];
  return { ...old, lines: lines.length > MAX_CLIENT_LINES ? lines.slice(-MAX_CLIENT_LINES) : lines };
}

export interface TaggedLine extends RunKitLine {
  service: string;
}

/** Interleaves several logs by time (then by service order, then seq) for the "All" view. */
export function interleave(logs: { service: string; lines: RunKitLine[] }[]): TaggedLine[] {
  const order = new Map(logs.map((l, i) => [l.service, i]));
  const all: TaggedLine[] = [];
  for (const l of logs) for (const line of l.lines) all.push({ ...line, service: l.service });
  all.sort((a, b) => a.t - b.t || order.get(a.service)! - order.get(b.service)! || a.seq - b.seq);
  return all.length > MAX_CLIENT_LINES ? all.slice(-MAX_CLIENT_LINES) : all;
}

/** Whether the run is still doing something (Stop makes sense). */
export function kitActive(k: Pick<RunKit, "state"> | undefined): boolean {
  return !!k && ["preparing", "setup", "starting", "running"].includes(k.state);
}

export interface AnsiSpan {
  text: string;
  /** Tailwind classes for the span's SGR style; "" for plain text. */
  cls: string;
}

// The 8 basic colours, normal and bright. Classes map to the board's palette
// so logs read well in light and dark themes.
const FG = ["text-ink-faint", "text-err", "text-ok", "text-warn", "text-info", "text-accent", "text-info", "text-ink"];

/**
 * Splits a log line on ANSI SGR escapes (colours, bold, dim). Other escape
 * sequences (cursor moves, erase line) are dropped. Text stays text: React
 * escapes it, so log content can never inject markup.
 */
export function parseAnsi(line: string): AnsiSpan[] {
  const out: AnsiSpan[] = [];
  let fg = -1;
  let bold = false;
  let dim = false;
  const cls = () => [fg >= 0 ? FG[fg] : "", bold ? "font-semibold" : "", dim ? "opacity-60" : ""].filter(Boolean).join(" ");
  // eslint-disable-next-line no-control-regex
  const re = /\x1b\[([0-9;?]*)([A-Za-z])|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)/g;
  let at = 0;
  let m: RegExpExecArray | null;
  const push = (text: string) => {
    if (!text) return;
    const c = cls();
    const prev = out[out.length - 1];
    if (prev && prev.cls === c) prev.text += text;
    else out.push({ text, cls: c });
  };
  while ((m = re.exec(line))) {
    push(line.slice(at, m.index));
    at = re.lastIndex;
    if (m[2] !== "m") continue;
    const codes = (m[1] || "0").split(";").map((s) => Number(s || 0));
    for (let i = 0; i < codes.length; i++) {
      const c = codes[i];
      if (c === 0) [fg, bold, dim] = [-1, false, false];
      else if (c === 1) bold = true;
      else if (c === 2) dim = true;
      else if (c === 22) [bold, dim] = [false, false];
      else if (c >= 30 && c <= 37) fg = c - 30;
      else if (c >= 90 && c <= 97) fg = c - 90;
      else if (c === 39) fg = -1;
      else if (c === 38 || c === 48) i += codes[i + 1] === 5 ? 2 : codes[i + 1] === 2 ? 4 : 0; // 256/true colour: skipped
    }
  }
  push(line.slice(at));
  return out;
}
