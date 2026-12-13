import { useLayoutEffect, useRef, useState, type MutableRefObject, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router";
import { useCard, useDecideGate, useGates, useSetup, type DecideGateVars } from "../api/queries";
import type { Card, Gate } from "../api/types";
import { TierBadge } from "../components/Badges";
import {
  CiPanel,
  DiffPanel,
  ErrorNote,
  Loading,
  PlanPanel,
  PlaywrightPanel,
  PreviewPanel,
  ReviewPanel,
  ThreadPanel,
} from "../components/Evidence";
import { Markdown } from "../components/Markdown";
import { useToast } from "../components/Toast";
import { useHotkeys, useProjectId } from "../hooks";
import { timeAgo } from "../lib/format";
import { GATE_LABEL, gateButtons, gateEvidence, type Evidence, type GateButton } from "../lib/gates";

export function Inbox() {
  const pid = useProjectId()!;
  const gates = useGates(pid);
  const [params, setParams] = useSearchParams();
  const list = gates.data ?? [];
  const wanted = Number(params.get("gate"));
  const current = list.find((g) => g.id === wanted) ?? list[0];
  const select = (g: Gate) => setParams({ gate: String(g.id) }, { replace: true });
  const step = (d: number) => {
    if (!list.length) return;
    const i = Math.max(0, list.findIndex((g) => g.id === current?.id));
    select(list[Math.max(0, Math.min(list.length - 1, i + d))]);
  };
  const approve = useRef<(() => void) | null>(null);
  useHotkeys({ j: () => step(1), k: () => step(-1), a: () => approve.current?.() });

  if (gates.isPending) return <Loading what="gates" />;
  if (gates.error) return <ErrorNote error={gates.error} />;
  if (!list.length)
    return (
      <div className="empty">
        <h2>Nothing needs you</h2>
        <p className="muted">Gates and escalations land here, oldest first.</p>
      </div>
    );

  return (
    <div className="inbox">
      <ol className="gate-list" aria-label="Open gates, oldest first">
        {list.map((g) => (
          <li key={g.id}>
            <button className={g.id === current?.id ? "selected" : ""} onClick={() => select(g)}>
              <span className={`gate-kind gk-${g.kind}`}>{GATE_LABEL[g.kind]}</span>
              <span className="gate-summary">{g.summary}</span>
              <span className="muted small">{timeAgo(g.opened_at)}</span>
            </button>
          </li>
        ))}
      </ol>
      {current && <GateDetail key={current.id} gate={current} approveRef={approve} />}
    </div>
  );
}

function GateDetail({ gate, approveRef }: { gate: Gate; approveRef: MutableRefObject<(() => void) | null> }) {
  const card = useCard(gate.card_id ?? undefined);
  const toast = useToast();
  const [note, setNote] = useState("");
  const buttons = gateButtons(gate.kind);
  const evidence = gateEvidence(gate.kind);

  const decide = useDecideGate<DecideGateVars & { label: string }>({
    onSuccess: (_g, { label }) => toast(`${label}: done`, "ok"),
  });
  const decideWith = (b: GateButton) =>
    decide.mutate({ id: gate.id, approve: b.decision === "approve", action: b.action, note, label: b.label });

  // `a` approves with the gate's primary action.
  useLayoutEffect(() => {
    const primary = buttons.find((b) => b.primary);
    approveRef.current = () => primary && !decide.isPending && decideWith(primary);
    return () => {
      approveRef.current = null;
    };
  });

  const c = card.data;
  return (
    <section className="gate-detail">
      <header className="gate-head">
        <div className="row">
          <span className={`gate-kind gk-${gate.kind}`}>{GATE_LABEL[gate.kind]}</span>
          {c && (
            <Link to={`/p/${gate.project_id}/card/${c.id}`} className="mono">
              {c.key}
            </Link>
          )}
          {c && <TierBadge tier={c.risk_tier} />}
          <span className="muted small">opened {timeAgo(gate.opened_at)}</span>
        </div>
        <h2>{c?.title ?? gate.summary}</h2>
        {c && gate.summary && <p>{gate.summary}</p>}
        <PayloadFacts payload={gate.payload} />
      </header>

      <div className="decision">
        <textarea
          rows={2}
          placeholder="Note: a hint or comment handed back with your decision"
          value={note}
          onChange={(e) => setNote(e.target.value)}
        />
        <div className="row wrap">
          {buttons.map((b) => (
            <button
              key={b.label}
              className={b.primary ? "primary" : b.danger ? "danger" : ""}
              title={b.hint + (b.usesNote ? " (uses the note)" : "")}
              disabled={decide.isPending}
              onClick={() => decideWith(b)}
            >
              {b.label}
              {b.primary && <kbd>a</kbd>}
            </button>
          ))}
        </div>
        <ul className="button-hints muted small">
          {buttons.map((b) => (
            <li key={b.label}>
              <b>{b.label}</b>: {b.hint}
              {b.usesNote ? " (uses the note)" : ""}
            </li>
          ))}
        </ul>
      </div>

      <div className="evidence">
        {evidence.map((e) => (
          <EvidenceSection key={e} kind={e} gate={gate} card={c} />
        ))}
      </div>
    </section>
  );
}

const EVIDENCE_TITLE: Record<Evidence, string> = {
  card: "Card",
  thread: "Thread",
  plan: "Plan",
  diff: "Diff",
  ci: "CI",
  review: "Review",
  playwright: "Playwright",
  preview: "Preview",
  setup: "Setup",
};

function EvidenceSection({ kind, gate, card }: { kind: Evidence; gate: Gate; card?: Card }) {
  const [open, setOpen] = useState(kind !== "ci");
  let body: ReactNode = null;
  if (kind === "setup") body = <SetupEvidence projectId={gate.project_id} />;
  else if (!gate.card_id) return null;
  else if (kind === "card") body = card ? <CardSummary card={card} /> : <Loading />;
  else if (kind === "thread") body = <ThreadPanel cardId={gate.card_id} compact />;
  else if (kind === "plan") body = <PlanPanel cardId={gate.card_id} gate={gate} />;
  else if (kind === "diff") body = <DiffPanel cardId={gate.card_id} />;
  else if (kind === "ci") body = <CiPanel cardId={gate.card_id} />;
  else if (kind === "review") body = <ReviewPanel cardId={gate.card_id} />;
  else if (kind === "playwright") body = <PlaywrightPanel cardId={gate.card_id} />;
  else if (kind === "preview") body = card ? <PreviewPanel card={card} /> : null;
  return (
    <section className="evidence-section">
      <button className="fold section-head" onClick={() => setOpen(!open)} aria-expanded={open}>
        <span className="caret">{open ? "▾" : "▸"}</span>
        {EVIDENCE_TITLE[kind]}
      </button>
      {open && <div className="section-body">{body}</div>}
    </section>
  );
}

function CardSummary({ card }: { card: Card }) {
  return (
    <div className="stack">
      {card.description ? <Markdown source={card.description} /> : <p className="muted">No description.</p>}
      {card.acceptance_criteria?.length > 0 && (
        <ol className="ac-list">
          {card.acceptance_criteria.map((a) => (
            <li key={a.key}>
              <span className="mono">{a.key}</span> <b>Given</b> {a.given} <b>when</b> {a.when} <b>then</b> {a.then}
            </li>
          ))}
        </ol>
      )}
      {card.risk_reasons?.length > 0 && <p className="muted small">Tier: {card.risk_reasons.join("; ")}</p>}
      {card.hint && <p className="small">Previous hint: {card.hint}</p>}
    </div>
  );
}

function SetupEvidence({ projectId }: { projectId: number }) {
  const s = useSetup(projectId);
  if (s.isPending) return <Loading />;
  if (s.error) return <ErrorNote error={s.error} />;
  return (
    <div className="stack">
      <p>
        Baseline: <b className={s.data.baseline_green ? "ok-text" : "error-text"}>{s.data.baseline_green ? "green" : "red"}</b>
        {" · "}
        {Object.keys(s.data.files ?? {}).length} setup files
        {s.data.hooks_found?.length ? ` · ${s.data.hooks_found.length} hooks found` : ""}
      </p>
      <Link to={`/p/${projectId}/setup`}>Review the setup files</Link>
    </div>
  );
}

/** Shows the scalar fields of a gate's payload; nested data stays behind a toggle. */
function PayloadFacts({ payload }: { payload: Record<string, unknown> | undefined }) {
  if (!payload) return null;
  const entries = Object.entries(payload);
  if (!entries.length) return null;
  const scalars = entries.filter(([, v]) => ["string", "number", "boolean"].includes(typeof v) && v !== "");
  const lists = entries.filter(([, v]) => Array.isArray(v) && v.every((x) => typeof x === "string")) as [string, string[]][];
  const rest = entries.filter(([k]) => !scalars.some(([s]) => s === k) && !lists.some(([s]) => s === k));
  return (
    <div className="payload">
      {scalars.length > 0 && (
        <dl className="facts">
          {scalars.map(([k, v]) => (
            <div key={k}>
              <dt>{k.replace(/_/g, " ")}</dt>
              <dd>{String(v)}</dd>
            </div>
          ))}
        </dl>
      )}
      {lists.map(([k, v]) =>
        v.length ? (
          <div key={k}>
            <b className="small">{k.replace(/_/g, " ")}</b>
            <ul className="small">
              {v.map((x, i) => (
                <li key={i}>{x}</li>
              ))}
            </ul>
          </div>
        ) : null,
      )}
      {rest.length > 0 && (
        <details>
          <summary className="muted small">More details</summary>
          <pre className="log small">{JSON.stringify(Object.fromEntries(rest), null, 2)}</pre>
        </details>
      )}
    </div>
  );
}
