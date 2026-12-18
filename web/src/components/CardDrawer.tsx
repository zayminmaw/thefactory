import { useEffect, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "react-router";
import { api, unwrap } from "../api/client";
import { qk, useCard, useGates, useRunEvents, useRuns } from "../api/queries";
import { COLUMN_LABEL, type Card, type Column, type Gate, type Run } from "../api/types";
import { rememberRun } from "../live/stream";
import { dateTime, duration, humanize, timeAgo } from "../lib/format";
import { awaitsMerge } from "../lib/moves";
import { GATE_LABEL, gateReason } from "../lib/gates";
import { formatCost, formatTokens } from "../lib/runEvents";
import { BackendMark, Spinner, StatusDot, TierBadge } from "./Badges";
import { CardImages } from "./Attachments";
import { CardEditor } from "./CardEditor";
import { CiPanel, DiffPanel, PlanPanel, PlaywrightPanel, previewUrl, ReviewPanel, ThreadPanel } from "./Evidence";
import { IconAlert, IconArrowRight, IconBranch, IconExternal, IconMore, IconX } from "./icons";
import { CardPRLink } from "./GitHub";
import { Markdown } from "./Markdown";
import { RunLog } from "./RunLog";
import { useToast } from "./Toast";
import { Badge, Button, buttonClass, Callout, cx, ErrorNote, Facts, IconButton, Loading, Menu, MenuItem, SectionLabel, Tabs, type Tone } from "./ui";

const TABS = [
  { id: "overview", label: "Overview" },
  { id: "thread", label: "Thread" },
  { id: "plan", label: "Plan" },
  { id: "changes", label: "Changes" },
  { id: "checks", label: "Checks" },
  { id: "runs", label: "Runs" },
] as const;
type Tab = (typeof TABS)[number]["id"];

/** The pipeline in order; Needs you is an off-ramp shown in the header instead. */
const STAGES: Column[] = ["todo", "ready", "planning", "building", "review", "verifying", "done"];

export function CardDrawer({ cardId, allCards, onClose }: { cardId: number; allCards: Card[]; onClose: () => void }) {
  const fromList = allCards.find((c) => c.id === cardId);
  const fetched = useCard(fromList ? undefined : cardId);
  const card = fromList ?? fetched.data;
  const [tab, setTab] = useState<Tab>("overview");
  // Editing belongs to one card; opening another card leaves edit mode.
  const [editingId, setEditingId] = useState<number | null>(null);
  const editing = editingId === cardId;
  const setEditing = (on: boolean) => setEditingId(on ? cardId : null);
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
    <aside
      aria-label="Card"
      className="fixed inset-y-0 right-0 z-30 flex w-[min(48rem,calc(100vw-16rem))] flex-col border-l border-line bg-surface shadow-drawer animate-slide-in"
    >
      {!card ? (
        <div className="p-6">{fetched.error ? <ErrorNote error={fetched.error} /> : <Loading what="card" />}</div>
      ) : (
        <>
          <header className="shrink-0 px-6 pt-4">
            <div className="flex items-center gap-2">
              <span className="font-mono text-xs font-medium text-ink-faint">{card.key}</span>
              <TierBadge tier={card.risk_tier} />
              {card.type !== "feature" && <Badge>{card.type}</Badge>}
              {card.merged && <Badge tone="ok">Merged</Badge>}
              <span className="flex-1" />
              {card.preview_port > 0 && (
                <a href={previewUrl(card.preview_port)} target="_blank" rel="noreferrer" className={buttonClass("secondary", "sm")}>
                  <IconExternal size={14} /> Preview
                </a>
              )}
              <CardMenu card={card} onEdit={() => (setTab("overview"), setEditing(true))} onDeleted={onClose} />
              <IconButton label="Close (Esc)" onClick={onClose}>
                <IconX />
              </IconButton>
            </div>
            <h2 className="mt-2 text-lg leading-snug font-semibold tracking-tight">{card.title}</h2>
            <Stepper card={card} />
            {gate && <GateCallout gate={gate} projectId={card.project_id} />}
            <Tabs tabs={TABS} value={tab} onChange={setTab} className="mt-4 -mx-1" />
          </header>
          <div className="min-h-0 flex-1 overflow-y-auto px-6 py-5 scrollbar-thin">
            {tab === "overview" &&
              (editing ? (
                <CardEditor key={card.id} card={card} allCards={allCards} onDone={() => setEditing(false)} />
              ) : (
                <Overview card={card} allCards={allCards} onEdit={() => setEditing(true)} onShowRuns={() => setTab("runs")} />
              ))}
            {tab === "thread" && <ThreadPanel cardId={card.id} closed={card.column === "done" && !gate} />}
            {tab === "plan" && <PlanPanel cardId={card.id} gate={gate} />}
            {tab === "changes" && <DiffPanel cardId={card.id} />}
            {tab === "checks" && <ChecksTab cardId={card.id} />}
            {tab === "runs" && <RunsTab card={card} />}
          </div>
        </>
      )}
    </aside>
  );
}

/** Where the card is in the pipeline. */
function tokenTitle(r: Run): string | undefined {
  if (!r.peak_context_tokens) return undefined;
  const n = (v: number) => v.toLocaleString();
  return `Prompt: ${n(r.input_tokens)} new, ${n(r.cache_write_tokens)} cache write, ${n(r.cache_read_tokens)} cache read. Output: ${n(r.output_tokens)}. Largest prompt: ${n(r.peak_context_tokens)}`;
}

function Stepper({ card }: { card: Card }) {
  const at = card.column === "needs_you" ? (card.return_column as Column) : card.column;
  const idx = STAGES.indexOf(at);
  return (
    <ol className="mt-4 flex items-center gap-1" aria-label="Pipeline">
      {STAGES.map((s, i) => {
        const done = idx > i || card.column === "done";
        const current = idx === i && card.column !== "done";
        const stuck = current && card.column === "needs_you";
        return (
          <li key={s} className="flex min-w-0 flex-1 flex-col gap-1.5" aria-current={current ? "step" : undefined}>
            <span
              className={cx(
                "h-1 rounded-full",
                stuck ? "bg-err" : current ? (card.run_state === "running" ? "bg-accent animate-pulse-dot" : "bg-accent") : done ? "bg-accent/45" : "bg-sunken",
              )}
            />
            <span className={cx("truncate text-[11px]", current ? (stuck ? "font-semibold text-err" : "font-semibold text-ink") : "text-ink-faint")}>
              {COLUMN_LABEL[s]}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

function GateCallout({ gate, projectId }: { gate: Gate; projectId: number }) {
  return (
    <Callout tone="err" icon={<IconAlert className="text-err" />} className="mt-4 items-center py-2.5">
      <div className="flex items-center gap-3">
        <div className="min-w-0 flex-1">
          <b className="font-semibold text-err">Needs you: {GATE_LABEL[gate.kind]}</b>
          {gate.summary && <div className="truncate text-ink-muted">{gateReason(gate.summary)}</div>}
        </div>
        <Link to={`/p/${projectId}/inbox?gate=${gate.id}`} className={buttonClass("primary", "sm")}>
          Decide <IconArrowRight size={14} />
        </Link>
      </div>
    </Callout>
  );
}

function Overview({ card, allCards, onEdit, onShowRuns }: { card: Card; allCards: Card[]; onEdit: () => void; onShowRuns: () => void }) {
  const runs = useRuns(card.id, card.run_state === "running");
  const current = (runs.data ?? []).filter((r) => r.status === "running").sort((a, b) => b.id - a.id)[0];
  return (
    <div className="flex flex-col gap-6">
      {runs.error && <ErrorNote error={runs.error} />}
      {current && (
        <button
          type="button"
          onClick={onShowRuns}
          className="flex cursor-pointer items-center gap-3 rounded-lg border border-accent-line bg-accent-soft px-3.5 py-2.5 text-left text-[13px] transition-colors hover:border-accent"
        >
          <Spinner />
          <span className="flex-1">
            <b className="font-semibold text-ink">{humanize(current.role)}</b> <span className="text-ink-muted">is working on {current.backend}</span>
            {current.model && <span className="text-ink-faint"> · {current.model}</span>}
          </span>
          <span className="text-xs text-ink-muted tabular-nums">{duration(current.started_at, null)}</span>
          <span className="text-xs font-medium text-accent">Watch log →</span>
        </button>
      )}

      <section>
        <div className="mb-2 flex items-center">
          <SectionLabel className="flex-1">Description</SectionLabel>
          <Button size="xs" variant="ghost" onClick={onEdit}>
            Edit card
          </Button>
        </div>
        {card.description ? <Markdown source={card.description} /> : <p className="text-[13px] text-ink-faint">No description.</p>}
        <CardImages cardId={card.id} className="mt-3" />
      </section>

      <section>
        <SectionLabel className="mb-2">Acceptance criteria</SectionLabel>
        {card.acceptance_criteria?.length ? (
          <ol className="flex flex-col divide-y divide-line rounded-lg border border-line">
            {card.acceptance_criteria.map((a) => (
              <li key={a.key} className="flex gap-3 px-3.5 py-2.5 text-[13px]">
                <span className="w-10 shrink-0 font-mono text-[11px] leading-5 text-ink-faint">{a.key}</span>
                <span className="leading-5">
                  <span className="text-ink-muted">Given</span> {a.given}, <span className="text-ink-muted">when</span> {a.when},{" "}
                  <span className="text-ink-muted">then</span> {a.then}
                </span>
              </li>
            ))}
          </ol>
        ) : (
          <p className="text-[13px] text-ink-faint">None yet. The Spec Checker will ask for some.</p>
        )}
      </section>

      <section>
        <SectionLabel className="mb-2">Details</SectionLabel>
        <Facts
          items={[
            ["Column", COLUMN_LABEL[card.column]],
            ...(card.held_for ? ([["Waiting for", `${COLUMN_LABEL[card.held_for as Column] ?? card.held_for} (manual column)`]] as [string, string][]) : []),
            ["Risk", card.risk_reasons?.length ? `${card.risk_tier} · ${card.risk_reasons.join("; ")}` : card.risk_tier || "not set"],
            [
              "Branch",
              card.branch ? (
                <span className="inline-flex items-center gap-1.5 font-mono text-xs">
                  <IconBranch size={13} className="text-ink-faint" />
                  {card.branch}
                  {card.pushed_sha && <span className="text-ink-faint">@ {card.pushed_sha.slice(0, 10)}</span>}
                </span>
              ) : (
                <span className="text-ink-faint">not created yet</span>
              ),
            ],
            ...(card.pushed_sha ? ([["Pull request", <CardPRLink card={card} />]] as [string, ReactNode][]) : []),
            [
              "Blocked by",
              card.blocked_by?.length ? (
                <span className="flex flex-wrap gap-1.5">
                  {card.blocked_by.map((id) => {
                    const b = allCards.find((c) => c.id === id);
                    const waitsForMerge = b ? awaitsMerge(b) : false;
                    return (
                      <Badge
                        key={id}
                        tone={b?.column === "done" && !waitsForMerge ? "ok" : "warn"}
                        title={waitsForMerge ? "Done but not merged yet: this card starts once you merge it" : undefined}
                      >
                        {b?.key ?? `#${id}`}
                        {waitsForMerge && " · not merged"}
                      </Badge>
                    );
                  })}
                </span>
              ) : (
                <span className="text-ink-faint">nothing</span>
              ),
            ],
            ["Labels", card.labels?.length ? card.labels.map((l) => `#${l}`).join(" ") : <span className="text-ink-faint">none</span>],
            ["Review round", String(card.review_round)],
            ["Stage attempt", String(card.stage_attempt)],
            ...(card.hint ? ([["Hint", card.hint]] as [string, string][]) : []),
            ["Created", dateTime(card.created_at)],
            ...(card.done_at ? ([["Done", dateTime(card.done_at)]] as [string, string][]) : []),
          ]}
        />
      </section>
    </div>
  );
}

function ChecksTab({ cardId }: { cardId: number }) {
  return (
    <div className="flex flex-col gap-8">
      <section>
        <SectionLabel className="mb-3">Review</SectionLabel>
        <ReviewPanel cardId={cardId} />
      </section>
      <section>
        <SectionLabel className="mb-3">CI</SectionLabel>
        <CiPanel cardId={cardId} />
      </section>
      <section>
        <SectionLabel className="mb-3">Playwright and smoke check</SectionLabel>
        <PlaywrightPanel cardId={cardId} />
      </section>
    </div>
  );
}

function RunsTab({ card }: { card: Card }) {
  const runs = useRuns(card.id);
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

  return (
    <div className="flex flex-col gap-6">
      {!sorted.length ? (
        <p className="text-[13px] text-ink-faint">No runs yet. Runs start when the card reaches Ready.</p>
      ) : (
        <>
          <div className="overflow-hidden rounded-lg border border-line">
            <table className="w-full text-[13px]">
              <thead className="bg-canvas text-left text-xs text-ink-muted">
                <tr>
                  <th className="px-3 py-2 font-medium">Role</th>
                  <th className="px-3 py-2 font-medium">Backend</th>
                  <th className="px-3 py-2 font-medium">Status</th>
                  <th className="px-3 py-2 font-medium">Started</th>
                  <th className="px-3 py-2 text-right font-medium">Turns</th>
                  <th className="px-3 py-2 text-right font-medium" title="Prompt tokens summed over turns, and the largest single prompt">
                    Tokens
                  </th>
                  <th className="px-3 py-2 text-right font-medium">Cost</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {sorted.map((r) => (
                  <tr
                    key={r.id}
                    onClick={() => setPicked(r.id)}
                    className={cx("cursor-pointer transition-colors", r.id === current?.id ? "bg-accent-soft" : "hover:bg-subtle")}
                  >
                    <td className="px-3 py-2 font-medium">
                      {humanize(r.role)}
                      {r.attempt > 1 && <span className="font-normal text-ink-faint"> #{r.attempt}</span>}
                    </td>
                    <td className="px-3 py-2">
                      <span className="flex items-center gap-1.5">
                        <BackendMark name={r.backend} />
                        <span className="truncate text-xs text-ink-faint">{r.model}</span>
                      </span>
                    </td>
                    <td className="px-3 py-2">
                      <RunStatus run={r} />
                    </td>
                    <td className="px-3 py-2 text-ink-muted" title={dateTime(r.started_at)}>
                      {timeAgo(r.started_at)} · {duration(r.started_at, r.ended_at)}
                    </td>
                    <td className="px-3 py-2 text-right tabular-nums">{r.num_turns || ""}</td>
                    <td className="px-3 py-2 text-right tabular-nums" title={tokenTitle(r)}>
                      {formatTokens(r.input_tokens + r.cache_write_tokens + r.cache_read_tokens)}
                    </td>
                    <td className="px-3 py-2 text-right tabular-nums">{formatCost(r.cost_estimate_usd)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {current && (
            <section className="flex flex-col gap-3">
              <div className="flex items-center gap-2">
                <h4 className="flex-1 text-sm font-semibold">
                  {humanize(current.role)} on {current.backend} <span className="font-normal text-ink-faint">· run {current.id}</span>
                </h4>
                {current.status === "running" && <CancelRun runId={current.id} />}
              </div>
              {current.error && <ErrorNote error={current.error} />}
              {events.isPending ? (
                <Loading what="events" />
              ) : events.error ? (
                <ErrorNote error={events.error} />
              ) : (
                <RunLog events={events.data} live={current.status === "running"} />
              )}
            </section>
          )}
        </>
      )}
      <History cardId={card.id} />
    </div>
  );
}

const RUN_STYLE: Partial<Record<Run["status"], { tone: Tone; text: string }>> = {
  running: { tone: "neutral", text: "text-accent" },
  succeeded: { tone: "ok", text: "text-ok" },
  failed: { tone: "err", text: "text-err" },
  rate_limited: { tone: "warn", text: "text-warn" },
};

function RunStatus({ run }: { run: Run }) {
  const { tone, text } = RUN_STYLE[run.status] ?? { tone: "neutral", text: "text-ink-muted" };
  return (
    <span className={cx("inline-flex items-center gap-1.5 text-[13px]", text)}>
      {run.status === "running" ? <Spinner className="size-3" /> : <StatusDot tone={tone} />}
      {run.status.replaceAll("_", " ")}
      {run.exit_code != null && run.exit_code !== 0 && <span className="text-ink-faint">exit {run.exit_code}</span>}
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
    <Button size="xs" variant="danger-ghost" onClick={() => m.mutate()} disabled={m.isPending}>
      Cancel run
    </Button>
  );
}

function History({ cardId }: { cardId: number }) {
  const history = useQuery({
    queryKey: qk.cardEvents(cardId),
    queryFn: () => unwrap(api.GET("/api/cards/{id}/events", { params: { path: { id: cardId } } })),
    staleTime: 0,
  });
  return (
    <section>
      <SectionLabel className="mb-3">Card history</SectionLabel>
      {history.isPending ? (
        <Loading />
      ) : history.error ? (
        <ErrorNote error={history.error} />
      ) : (
        <ol className="relative flex flex-col gap-3 border-l border-line pl-4">
          {history.data.map((e) => (
            <li key={e.id} className="relative text-[13px]">
              <span className="absolute top-1.5 -left-[21px] size-2 rounded-full border-2 border-surface bg-line-strong" />
              <div>
                <span className="font-medium">{COLUMN_LABEL[e.from_column as Column] ?? e.from_column}</span>
                {e.to_column !== e.from_column && (
                  <>
                    {" → "}
                    <span className="font-medium">{COLUMN_LABEL[e.to_column as Column] ?? e.to_column}</span>
                  </>
                )}
                {e.reason && <span className="text-ink-muted"> · {e.reason}</span>}
              </div>
              <div className="text-xs text-ink-faint">
                {e.actor} · {dateTime(e.at)}
              </div>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}

type Action = "cancel" | "retry" | "unlock" | "merged" | "rebase" | "delete";

function CardMenu({ card, onEdit, onDeleted }: { card: Card; onEdit: () => void; onDeleted: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const navigate = useNavigate();
  const p = { params: { path: { id: card.id } } };
  const act = useMutation({
    mutationFn: async (what: Action) => {
      if (what === "merged") return unwrap(api.POST("/api/cards/{id}/merged", p));
      if (what === "rebase") return unwrap(api.POST("/api/cards/{id}/rebase", p));
      if (what === "cancel") return unwrap(api.POST("/api/cards/{id}/cancel", p));
      if (what === "retry") return unwrap(api.POST("/api/cards/{id}/retry", p));
      if (what === "unlock") return unwrap(api.POST("/api/cards/{id}/unlock-tests", p));
      return unwrap(api.DELETE("/api/cards/{id}", p));
    },
    onSuccess: (_d, what) => {
      toast({ cancel: "Run cancelled", retry: "Retry started", unlock: "Tests unlocked", merged: `${card.key} marked merged. Cards waiting on it start shortly.`, rebase: `Rebasing ${card.key}; the card's thread says how it went.`, delete: "Card deleted" }[what], "ok");
      if (what !== "delete") {
        qc.invalidateQueries({ queryKey: qk.cardEvents(card.id) });
        return;
      }
      qc.removeQueries({ queryKey: qk.cardEvents(card.id) });
      qc.setQueryData<Card[]>(qk.cards(card.project_id), (l) => l?.filter((c) => c.id !== card.id));
      onDeleted();
      navigate(`/p/${card.project_id}`);
    },
  });
  return (
    <Menu
      align="right"
      trigger={({ toggle, open }) => (
        <IconButton label="Card actions" onClick={toggle} aria-expanded={open} aria-haspopup="menu">
          <IconMore />
        </IconButton>
      )}
    >
      {(close) => {
        const run = (what: Action) => {
          close();
          act.mutate(what);
        };
        return (
          <div className="w-72">
            <MenuItem onClick={() => (close(), onEdit())}>Edit card</MenuItem>
            <MenuItem hint="Runs the current column's stage again." onClick={() => run("retry")}>
              Retry stage
            </MenuItem>
            <MenuItem hint="SIGINT, then SIGTERM after a grace period." disabled={card.run_state !== "running"} onClick={() => run("cancel")}>
              Cancel run
            </MenuItem>
            <MenuItem hint="Let the Implementer change the Test Author's contract tests." onClick={() => run("unlock")}>
              Unlock tests
            </MenuItem>
            {awaitsMerge(card) && (
              <MenuItem hint="Rebase onto the latest default branch, run CI and push again. Conflicts or failing CI send the card back to Verifying." onClick={() => run("rebase")}>
                Rebase onto default branch
              </MenuItem>
            )}
            {awaitsMerge(card) && (
              <MenuItem
                hint="For a merge the check cannot see, or a pull request you closed because the work is no longer needed."
                onClick={() =>
                  (close(),
                  confirm(
                    `Mark ${card.key} as merged? Cards waiting on it start from the default branch as it is now, so if you closed its pull request without merging, they will not see its work.`,
                  ) && act.mutate("merged"))
                }
              >
                Mark merged
              </MenuItem>
            )}
            <div className="my-1 border-t border-line" />
            <MenuItem danger hint="Cancels any run and removes the worktree." onClick={() => (close(), confirm(`Delete ${card.key}? This removes its worktree.`) && act.mutate("delete"))}>
              Delete card
            </MenuItem>
          </div>
        );
      }}
    </Menu>
  );
}
