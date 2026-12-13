// openapi.yaml does not state the unit of int64 timestamps. The server uses
// Unix milliseconds; values below 1e12 are treated as seconds to be safe.
export function toMs(t: number | null | undefined): number {
  if (!t) return 0;
  return t < 1e12 ? t * 1000 : t;
}

export function timeAgo(t: number | null | undefined, now = Date.now()): string {
  const ms = toMs(t);
  if (!ms) return "";
  const s = Math.max(0, Math.round((now - ms) / 1000));
  if (s < 60) return `${s}s ago`;
  const m = Math.round(s / 60);
  if (m < 60) return `${m}m ago`;
  const h = Math.round(m / 60);
  if (h < 48) return `${h}h ago`;
  return `${Math.round(h / 24)}d ago`;
}

export function dateTime(t: number | null | undefined): string {
  const ms = toMs(t);
  return ms ? new Date(ms).toLocaleString() : "";
}

export function duration(from: number | null | undefined, to: number | null | undefined): string {
  const a = toMs(from);
  const b = toMs(to) || Date.now();
  if (!a) return "";
  const s = Math.max(0, Math.round((b - a) / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ${s % 60}s`;
  return `${Math.floor(m / 60)}h ${m % 60}m`;
}

export function pct(x: number): string {
  return Number.isFinite(x) ? `${Math.round(x * 100)}%` : "–";
}

export function num(x: number, digits = 1): string {
  return Number.isFinite(x) ? x.toFixed(digits) : "–";
}

/** "spec_checker" -> "Spec checker". */
/** snake_case key to a sentence-case label: "test_author" -> "Test author". */
export function humanize(key: string): string {
  const s = key.replace(/_/g, " ").trim();
  return s ? s[0].toUpperCase() + s.slice(1) : "";
}
