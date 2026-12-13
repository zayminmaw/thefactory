import type { BackendState } from "../api/types";
import { Badge, cx, type Tone } from "./ui";

const TIER_TONE: Record<string, Tone> = { low: "ok", medium: "warn", high: "err" };

const TIER_SHORT: Record<string, string> = { low: "Low", medium: "Med", high: "High" };

/** Risk tier as a small labelled pill. */
export function TierBadge({ tier, compact }: { tier: string; compact?: boolean }) {
  if (!tier) return null;
  return (
    <Badge tone={TIER_TONE[tier] ?? "neutral"} className="px-1.5 capitalize" title={`${tier} risk`}>
      <span className="size-1.5 rounded-full bg-current" aria-hidden="true" />
      {compact ? (TIER_SHORT[tier] ?? tier) : tier}
    </Badge>
  );
}

/** A neutral text mark per backend; vendor logos are not used. */
export function BackendMark({ name, title }: { name: string; title?: string }) {
  return (
    <span
      className="inline-flex h-5 items-center rounded border border-line bg-subtle px-1.5 font-mono text-[10.5px] font-medium text-ink-muted"
      title={title ?? name}
    >
      {name}
    </span>
  );
}

export function Spinner({ label = "running", className }: { label?: string; className?: string }) {
  return (
    <span
      role="img"
      aria-label={label}
      title={label}
      className={cx("inline-block size-3.5 shrink-0 rounded-full border-2 border-accent/25 border-t-accent animate-spin-slow", className)}
    />
  );
}

export const BACKEND_STATE_LABEL: Record<BackendState, string> = {
  ready: "ready",
  busy: "busy",
  rate_limited: "rate limited",
  signed_out: "signed out",
  not_installed: "not installed",
  disabled: "off",
};

export const BACKEND_TONE: Record<BackendState, Tone> = { ready: "ok", busy: "accent", rate_limited: "warn", signed_out: "err", not_installed: "neutral", disabled: "neutral" };

const DOT: Record<Tone, string> = { neutral: "bg-ink-faint", accent: "bg-accent", ok: "bg-ok", warn: "bg-warn", err: "bg-err", info: "bg-info" };

export function StatusDot({ tone, pulse, className }: { tone: Tone; pulse?: boolean; className?: string }) {
  return <span className={cx("inline-block size-2 shrink-0 rounded-full", DOT[tone], pulse && "animate-pulse-dot", className)} aria-hidden="true" />;
}

export function BackendDot({ state, className }: { state: BackendState; className?: string }) {
  return <StatusDot tone={BACKEND_TONE[state] ?? "neutral"} pulse={state === "busy"} className={className} />;
}
