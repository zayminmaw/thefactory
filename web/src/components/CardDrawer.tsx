import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "react-router";
import { api, unwrap } from "../api/client";
import { qk, useCard, useGates, useRunEvents, useRuns } from "../api/queries";
import { COLUMN_LABEL, type Card, type Column, type Run } from "../api/types";
import { rememberRun } from "../live/stream";
import { dateTime, duration, timeAgo } from "../lib/format";
import { GATE_LABEL } from "../lib/gates";
import { formatCost } from "../lib/runEvents";
import { BackendMark, Spinner, TierBadge } from "./Badges";
import { CardEditor } from "./CardEditor";
import { CiPanel, DiffPanel, ErrorNote, Loading, PlanPanel, PlaywrightPanel, PreviewPanel, ReviewPanel, ThreadPanel } from "./Evidence";
import { RunLog } from "./RunLog";
import { useToast } from "./Toast";

const TABS = ["Overview", "Thread", "Plan", "Diff", "Runs", "CI", "Review", "Playwright", "Preview", "Actions"] as const;
type Tab = (typeof TABS)[number];

export function CardDrawer({ cardId, allCards, onClose }: { cardId: number; allCards: Card[]; onClose: () => void }) {
  const fromList = allCards.find((c) => c.id === cardId);
  const fetched = useCard(fromList ? undefined : cardId);
  const card = fromList ?? fetched.data;
  const [tab, setTab] = useState<Tab>("Overview");
  const gates = useGates(card?.project_id);
  const gate = gates.data?.find((g) => g.card_id === cardId && g.status === "open");

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape" && !document.querySelector(".modal-backdrop")) onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  return (
    <aside className="drawer" aria-label="Card">
      {!card ? (
        fetched.error ? (
          <ErrorNote error={fetched.error} />
        ) : (
          <Loading what="card" />
        )
      ) : (
        <>
          <header className="drawer-head">
            <div className="row">
              <span className="mono muted">{card.key}</span>
              <TierBadge tier={card.risk_tier} />
              <span className="badge">{COLUMN_LABEL[card.column]}</span>
              {card.run_state === "running" && <Spinner />}
              {card.held_for && <span className="badge info">held for {COLUMN_LABEL[card.held_for as Column] ?? card.held_for}</span>}
              {card.merged && <span className="badge ok">merged</span>}
              <span className="grow" />
              <button className="ghost" onClick={onClose} aria-label="Close drawer" title="Close (Esc)">
                ×
              </button>
            </div>
            <h2>{card.title}</h2>
            {gate && (
              <div className="gate-note">
                Waiting on you: <b>{GATE_LABEL[gate.kind]}</b> — {gate.summary}{" "}
                <Link to={`/p/${card.project_id}/inbox?gate=${gate.id}`}>open in Needs you</Link>
              </div>
            )}
            <nav className="tabs" role="tablist">
              {TABS.map((t) => (
                <button key={t} role="tab" aria-selected={tab === t} className={tab === t ? "active" : ""} onClick={() => setTab(t)}>
                  {t}
                </button>
              ))}
            </nav>
          </header>
          <div className="drawer-body">
            {tab === "Overview" && <CardEditor key={card.id} card={card} allCards={allCards} />}
            {tab === "Thread" && <ThreadPanel cardId={card.id} />}
            {tab === "Plan" && <PlanPanel cardId={card.id} gate={gate} />}
            {tab === "Diff" && <DiffPanel cardId={card.id} />}
            {tab === "Runs" && <RunsTab cardId={card.id} />}
            {tab === "CI" && <CiPanel cardId={card.id} />}
            {tab === "Review" && <ReviewPanel cardId={card.id} />}
            {tab === "Playwright" && <PlaywrightPanel cardId={card.id} />}
            {tab === "Preview" && <PreviewPanel card={card} />}
            {tab === "Actions" && <ActionsTab card={card} onDeleted={onClose} />}
          </div>
        </>
      )}
    </aside>
  );
}

function RunsTab({ cardId }: { cardId: number }) {
  const runs = useRuns(cardId);
  const qc = useQueryClient();
  const sorted = [...(runs.data ?? [])].sort((a, b) => b.id - a.id);
  const [picked, setPicked] = useState<number | undefined>();
  const current = sorted.find((r) => r.id === picked) ?? sorted[0];
  const events = useRunEvents(current?.id);

  const newest = sorted[0];
  useEffect(() => {
    if (newest) rememberRun(qc, newest);
  }, [qc, newest]);

  if (runs.isPending) return <Loading what="runs" />;
  if (runs.error) return <ErrorNote error={runs.error} />;
  if (!sorted.length) return <p className="muted">No runs yet.</p>;

  return (
    <div className="runs">
      <table className="table runs-table">
        <thead>
          <tr>
            <th>Role</th>
            <th>Backend</th>
            <th>Status</th>
            <th>Time</th>
            <th>Turns</th>
            <th>Cost</th>
          </tr>
        </thead>
        <tbody>
          {sorted.map((r) => (
            <tr key={r.id} className={r.id === current?.id ? "selected" : ""} onClick={() => setPicked(r.id)}>
              <td>
                {r.role}
                {r.attempt > 1 && <span className="muted"> #{r.attempt}</span>}
              </td>
              <td>
                <BackendMark name={r.backend} /> <span className="muted small">{r.model}</span>
              </td>
              <td>
                <RunStatus run={r} />
              </td>
              <td title={dateTime(r.started_at)}>
                {timeAgo(r.started_at)} · {duration(r.started_at, r.ended_at)}
              </td>
              <td>{r.num_turns || ""}</td>
              <td>{formatCost(r.cost_estimate_usd)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      {current && (
        <section className="run-detail">
          <div className="row">
            <h4>
              Run {current.id}: {current.role} on {current.backend}
            </h4>
            {current.status === "running" && <CancelRun runId={current.id} />}
          </div>
          {current.error && <p className="error-text">{current.error}</p>}
          {events.isPending ? (
            <Loading what="events" />
          ) : events.error ? (
            <ErrorNote error={events.error} />
          ) : (
            <RunLog events={events.data} live={current.status === "running"} />
          )}
        </section>
      )}
    </div>
  );
}

function RunStatus({ run }: { run: Run }) {
  return (
    <span className={`run-status rs-${run.status}`}>
      {run.status === "running" && <Spinner />} {run.status}
      {run.exit_code != null && run.exit_code !== 0 && <span className="muted"> (exit {run.exit_code})</span>}
    </span>
  );
}

function CancelRun({ runId }: { runId: number }) {
  const toast = useToast();
  const m = useMutation({
    mutationFn: () => unwrap(api.POST("/api/runs/{id}/cancel", { params: { path: { id: runId } } })),
    onSuccess: () => toast("Cancel sent", "ok"),
  });
  return (
    <button className="small" onClick={() => m.mutate()} disabled={m.isPending}>
      Cancel run
    </button>
  );
}

function ActionsTab({ card, onDeleted }: { card: Card; onDeleted: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const navigate = useNavigate();
  const history = useQuery({
    queryKey: qk.cardEvents(card.id),
    queryFn: () => unwrap(api.GET("/api/cards/{id}/events", { params: { path: { id: card.id } } })),
    staleTime: 0,
  });
  const p = { params: { path: { id: card.id } } };
  const act = useMutation({
    mutationFn: async (what: "cancel" | "retry" | "unlock" | "delete") => {
      if (what === "cancel") return unwrap(api.POST("/api/cards/{id}/cancel", p));
      if (what === "retry") return unwrap(api.POST("/api/cards/{id}/retry", p));
      if (what === "unlock") return unwrap(api.POST("/api/cards/{id}/unlock-tests", p));
      return unwrap(api.DELETE("/api/cards/{id}", p));
    },
    onSuccess: (_d, what) => {
      toast({ cancel: "Run cancelled", retry: "Retry started", unlock: "Tests unlocked", delete: "Card deleted" }[what], "ok");
      if (what === "delete") {
        qc.setQueryData<Card[]>(qk.cards(card.project_id), (l) => l?.filter((c) => c.id !== card.id));
        onDeleted();
        navigate(`/p/${card.project_id}`);
      } else {
        history.refetch();
      }
    },
  });

  return (
    <div className="stack">
      <div className="actions">
        <ActionRow label="Cancel run" hint="Stops the current run (SIGINT, then SIGTERM after a grace period)." disabled={card.run_state !== "running"} onClick={() => act.mutate("cancel")} />
        <ActionRow label="Retry stage" hint="Runs the current column's stage again." onClick={() => act.mutate("retry")} />
        <ActionRow label="Unlock tests" hint="Lets the Implementer change the Test Author's contract tests for this card." onClick={() => act.mutate("unlock")} />
        <ActionRow
          label="Delete card"
          danger
          hint="Cancels any run, removes the worktree and deletes the card."
          onClick={() => confirm(`Delete ${card.key}? This removes its worktree.`) && act.mutate("delete")}
        />
      </div>
      <dl className="facts">
        <dt>Branch</dt>
        <dd className="mono">{card.branch || "–"}</dd>
        <dt>Pushed</dt>
        <dd className="mono">{card.pushed_sha ? card.pushed_sha.slice(0, 12) : "–"}</dd>
        <dt>Review round</dt>
        <dd>{card.review_round}</dd>
        <dt>Stage attempt</dt>
        <dd>{card.stage_attempt}</dd>
        {card.hint && (
          <>
            <dt>Hint</dt>
            <dd>{card.hint}</dd>
          </>
        )}
        <dt>Created</dt>
        <dd>{dateTime(card.created_at)}</dd>
        {card.done_at ? (
          <>
            <dt>Done</dt>
            <dd>{dateTime(card.done_at)}</dd>
          </>
        ) : null}
      </dl>
      <h4>History</h4>
      {history.isPending ? (
        <Loading />
      ) : history.error ? (
        <ErrorNote error={history.error} />
      ) : (
        <ol className="history">
          {history.data.map((e) => (
            <li key={e.id}>
              <span className="muted">{dateTime(e.at)}</span> {e.from_column}
              {e.to_column !== e.from_column && ` → ${e.to_column}`} <span className="muted">({e.actor})</span> {e.reason}
            </li>
          ))}
        </ol>
      )}
    </div>
  );
}

function ActionRow({ label, hint, onClick, disabled, danger }: { label: string; hint: string; onClick: () => void; disabled?: boolean; danger?: boolean }) {
  return (
    <div className="action-row">
      <button className={danger ? "danger" : ""} onClick={onClick} disabled={disabled}>
        {label}
      </button>
      <span className="muted small">{hint}</span>
    </div>
  );
}
