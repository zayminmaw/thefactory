import type { BackendState } from "../api/types";

export function TierBadge({ tier }: { tier: string }) {
  if (!tier) return null;
  return <span className={`badge tier tier-${tier}`} title={`${tier} risk`}>{tier[0].toUpperCase()}</span>;
}

/** A neutral text mark per backend; vendor logos are not used. */
export function BackendMark({ name, title }: { name: string; title?: string }) {
  const short = name === "claude" ? "cl" : name === "codex" ? "cx" : name.slice(0, 2);
  return (
    <span className={`backend-mark backend-${name}`} title={title ?? name}>
      {short}
    </span>
  );
}

export function Spinner({ label = "running" }: { label?: string }) {
  return <span className="spinner" role="img" aria-label={label} title={label} />;
}

export const BACKEND_STATE_LABEL: Record<BackendState, string> = {
  ready: "ready",
  busy: "busy",
  rate_limited: "rate limited",
  signed_out: "signed out",
  not_installed: "not installed",
};

export function StatusDot({ state }: { state: string }) {
  return <span className={`dot dot-${state}`} aria-hidden="true" />;
}
