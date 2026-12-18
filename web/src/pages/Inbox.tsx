import { useLayoutEffect, useMemo, useRef, useState, type MutableRefObject, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router";
import { useCard, useCards, useDecideGate, useGates, useSetup, type DecideGateVars } from "../api/queries";
import type { Card, Gate, GateKind } from "../api/types";
import { TierBadge } from "../components/Badges";
import { CiPanel, DiffPanel, PlanPanel, PlaywrightPanel, PreviewPanel, ReviewPanel, ThreadPanel } from "../components/Evidence";
import { IconArrowRight, IconCheck, IconInbox } from "../components/icons";
import { Markdown } from "../components/Markdown";
import { useToast } from "../components/Toast";
import { Badge, Button, cx, Disclosure, EmptyState, ErrorNote, Facts, Loading, type Tone } from "../components/ui";
import { useHotkeys, useProjectId } from "../hooks";
import { composeAnswers, gateQuestions, questionLabel } from "../lib/answers";
import { humanize, timeAgo } from "../lib/format";
import { GATE_LABEL, gateButtons, gateCause, gateDetail, gateEvidence, gateHasDetail, gateHeadline, gateReason, repeatsSummary, type Evidence, type GateButton } from "../lib/gates";

const GATE_TONE: Record<GateKind, Tone> = {
  spec_questions: "warn",
  plan_approval: "accent",
  push_approval: "ok",
  fixer_exhausted: "err",
  review_exhausted: "err",
  memory_proposal: "info",
  escalation: "err",
  setup_approval: "accent",
  merge_blocked: "warn",
  pr_feedback: "info",
};

export function Inbox() {
  const pid = useProjectId()!;
  const gates = useGates(pid);
  const cards = useCards(pid);
  const cardById = useMemo(() => new Map((cards.data ?? []).map((c) => [c.id, c])), [cards.data]);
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
  if (cards.error) return <ErrorNote error={cards.error} />;
  if (!list.length)
    return (
      <EmptyState icon={<IconCheck size={18} />} title="Nothing needs you">
        Plan approvals, push approvals, questions and escalations land here, oldest first.
      </EmptyState>
    );

  return (
    <div className="flex h-full min-h-0">
      <div className="flex w-[22rem] shrink-0 flex-col border-r border-line bg-surface">
        <header className="flex h-14 shrink-0 items-center gap-2 border-b border-line px-4">
          <IconInbox className="text-ink-muted" />
          <h1 className="text-[15px] font-semibold">Needs you</h1>
          <span className="text-xs text-ink-faint tabular-nums">{list.length}</span>
          <span className="flex-1" />
          <span className="flex items-center gap-1 text-[11px] text-ink-faint">
            <kbd>j</kbd>
            <kbd>k</kbd> <kbd>a</kbd> approve
          </span>
        </header>
        <ol className="flex-1 overflow-y-auto p-2 scrollbar-thin" aria-label="Open gates, oldest first">
          {list.map((g) => {
            const c = g.card_id != null ? cardById.get(g.card_id) : undefined;
            const active = g.id === current?.id;
            return (
              <li key={g.id}>
                <button
                  type="button"
                  onClick={() => select(g)}
                  aria-current={active}
                  className={cx(
                    "flex w-full cursor-pointer flex-col gap-1 rounded-lg px-3 py-2.5 text-left transition-colors",
                    active ? "bg-accent-soft ring-1 ring-accent-line" : "hover:bg-subtle",
                  )}
                >
                  <div className="flex items-center gap-2">
                    <Badge tone={GATE_TONE[g.kind]}>{GATE_LABEL[g.kind]}</Badge>
                    <span className="flex-1" />
                    <span className="text-[11px] text-ink-faint">{timeAgo(g.opened_at)}</span>
                  </div>
                  <div className="flex items-baseline gap-1.5 text-[13px]">
                    {c && <span className="shrink-0 font-mono text-[11px] text-ink-faint">{c.key}</span>}
                    <span className="truncate font-medium text-ink">{c?.title ?? gateHeadline(g.summary, 60)}</span>
                  </div>
                  {c && g.summary && <Reason summary={g.summary} className="line-clamp-2 text-xs" />}
                </button>
              </li>
            );
          })}
        </ol>
      </div>
      <div className="min-w-0 flex-1 overflow-y-auto scrollbar-thin">
        {current && <GateDetail key={current.id} gate={current} listed={current.card_id ? cardById.get(current.card_id) : undefined} approveRef={approve} />}
      </div>
    </div>
  );
}

function GateDetail({ gate, listed, approveRef }: { gate: Gate; listed?: Card; approveRef: MutableRefObject<(() => void) | null> }) {
  // The board's card list usually has the card; fetch it only when it doesn't.
  const fetched = useCard(listed ? undefined : (gate.card_id ?? undefined));
  const toast = useToast();
  const [note, setNote] = useState("");
  const questions = gateQuestions(gate.payload);
  const [answers, setAnswers] = useState<string[]>(() => questions.map(() => ""));
  const evidence = gateEvidence(gate.kind);

  const decide = useDecideGate<DecideGateVars & { label: string }>({
    onSuccess: (_g, { label }) => toast(`${label}: done`, "ok"),
  });
  const decideWith = (b: GateButton) =>
    decide.mutate({
      id: gate.id,
      approve: b.decision === "approve",
      action: b.action,
      note: composeAnswers(questions, answers, note),
      label: b.label,
    });

  // `a` approves with the gate's primary action.
  useLayoutEffect(() => {
    const primary = buttons.find((b) => b.primary);
    approveRef.current = () => primary && !busy && decideWith(primary);
    return () => {
      approveRef.current = null;
    };
  });

  const c = listed ?? fetched.data;
  // A card that already may edit protected paths needs no grant button.
  const buttons = gateButtons(gate.kind).filter((b) => b.action !== "allow_protected" || !c?.allow_protected);
  const busy = decide.isPending;
  const noteUsed = buttons.some((b) => b.usesNote);
  const heading = c?.title ?? gateHeadline(gate.summary);
  return (
    <div className="mx-auto flex max-w-4xl flex-col gap-5 px-8 py-6">
      <header className="flex flex-col gap-2">
        <div className="flex items-center gap-2">
          <Badge tone={GATE_TONE[gate.kind]}>{GATE_LABEL[gate.kind]}</Badge>
          {c && (
            <Link to={`/p/${gate.project_id}/card/${c.id}`} className="font-mono text-xs text-ink-muted hover:text-accent">
              {c.key}
            </Link>
          )}
          {c && <TierBadge tier={c.risk_tier} />}
          <span className="text-xs text-ink-faint">opened {timeAgo(gate.opened_at)}</span>
          <span className="flex-1" />
          {c && (
            <Link to={`/p/${gate.project_id}/card/${c.id}`} className="flex items-center gap-1 text-xs font-medium text-accent hover:underline">
              Open card <IconArrowRight size={12} />
            </Link>
          )}
        </div>
        <h2 className="text-xl font-semibold tracking-tight">{heading}</h2>
        {gate.summary && (gateHasDetail(gate.summary) || gateReason(gate.summary, Infinity) !== heading) && <Why summary={gate.summary} />}
        <PayloadFacts payload={questions.length ? { ...gate.payload, questions: undefined } : gate.payload} summary={gate.summary} />
      </header>

      {questions.length > 0 && (
        <QuestionAnswers
          questions={questions}
          answers={answers}
          onChange={(i, v) => setAnswers((a) => a.map((x, j) => (j === i ? v : x)))}
        />
      )}

      <section className="sticky top-0 z-10 rounded-xl border border-line bg-surface/95 p-3 shadow-card backdrop-blur">
        <textarea
          rows={2}
          className="mb-3"
          aria-label={questions.length ? "Anything else" : "Note"}
          placeholder={
            questions.length
              ? "Anything else (optional): sent after your answers"
              : noteUsed
                ? "Note: a hint or comment handed back with your decision"
                : "Note (optional), recorded with your decision"
          }
          value={note}
          onChange={(e) => setNote(e.target.value)}
        />
        <div className="flex flex-wrap items-center gap-2">
          {buttons.map((b) => (
            <Button
              key={b.label}
              variant={b.primary ? "primary" : b.danger ? "danger-ghost" : "secondary"}
              size="md"
              title={b.hint + (b.usesNote ? " (uses the note)" : "")}
              disabled={busy}
              onClick={() => decideWith(b)}
            >
              {b.label}
              {b.primary && <kbd className="border-white/30 bg-white/15 text-current">a</kbd>}
            </Button>
          ))}
        </div>
        <ul className="mt-2.5 flex flex-wrap gap-x-4 gap-y-1 text-xs text-ink-faint">
          {buttons.map((b) => (
            <li key={b.label}>
              <b className="font-medium text-ink-muted">{b.label}:</b> {b.hint}
              {b.usesNote ? " (uses the note)" : ""}
            </li>
          ))}
        </ul>
      </section>

      <div className="flex flex-col gap-3">
        {evidence.map((e) => (
          <EvidenceSection key={e} kind={e} gate={gate} card={c} />
        ))}
      </div>
    </div>
  );
}

/** The gate's reason: a headline, with any log tail folded below it. */
function Reason({ summary, className }: { summary: string; className?: string }) {
  const cause = gateCause(summary);
  return (
    <div className={cx("text-ink-muted", className)}>
      {gateHeadline(summary, 400)}
      {cause && (
        <>
          {": "}
          <span className="font-medium text-ink">{cause}</span>
        </>
      )}
    </div>
  );
}

function Why({ summary }: { summary: string }) {
  const [open, setOpen] = useState(false);
  const more = gateHasDetail(summary);
  return (
    <div className="flex flex-col gap-2">
      <Reason summary={summary} className="text-[14px]" />
      {more && (
        <>
          <button type="button" className="self-start cursor-pointer text-xs font-medium text-accent hover:underline" onClick={() => setOpen(!open)}>
            {open ? "Hide details" : "Show full details"}
          </button>
          {open && <pre className="log">{gateDetail(summary)}</pre>}
        </>
      )}
    </div>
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
    <Disclosure title={EVIDENCE_TITLE[kind]} defaultOpen={kind !== "ci"}>
      {body}
    </Disclosure>
  );
}

function CardSummary({ card }: { card: Card }) {
  return (
    <div className="flex flex-col gap-3">
      {card.description ? <Markdown source={card.description} /> : <p className="text-[13px] text-ink-faint">No description.</p>}
      {card.acceptance_criteria?.length > 0 && (
        <ol className="flex flex-col gap-1.5 text-[13px]">
          {card.acceptance_criteria.map((a) => (
            <li key={a.key} className="flex gap-3">
              <span className="w-10 shrink-0 font-mono text-[11px] leading-5 text-ink-faint">{a.key}</span>
              <span>
                <span className="text-ink-muted">Given</span> {a.given}, <span className="text-ink-muted">when</span> {a.when},{" "}
                <span className="text-ink-muted">then</span> {a.then}
              </span>
            </li>
          ))}
        </ol>
      )}
      {card.risk_reasons?.length > 0 && <p className="text-xs text-ink-faint">Tier: {card.risk_reasons.join("; ")}</p>}
      {card.hint && <p className="text-[13px]">Previous hint: {card.hint}</p>}
    </div>
  );
}

function SetupEvidence({ projectId }: { projectId: number }) {
  const s = useSetup(projectId);
  if (s.isPending) return <Loading />;
  if (s.error) return <ErrorNote error={s.error} />;
  return (
    <div className="flex flex-col gap-2 text-[13px]">
      <p>
        Baseline: <b className={s.data.baseline_green ? "text-ok" : "text-err"}>{s.data.baseline_green ? "green" : "red"}</b>
        {" · "}
        {Object.keys(s.data.files).length} setup files
        {s.data.hooks_found?.length ? ` · ${s.data.hooks_found.length} hooks found` : ""}
      </p>
      <Link className="font-medium text-accent hover:underline" to={`/p/${projectId}/setup`}>
        Review the setup files →
      </Link>
    </div>
  );
}

/** Internal ids (proposal_id, run_id, ...) mean nothing to the reader; the page already links what matters. */
const isInternalId = (k: string) => k === "id" || k.endsWith("_id");

/** One prose line of a payload list (an agent's question, say). A leading
 * "BLOCKING:" or "NON-BLOCKING, …:" label becomes a badge above the text. */
function ProseItem({ text }: { text: string }) {
  const q = questionLabel(text);
  return (
    <li className="py-2 [overflow-wrap:anywhere] first:pt-0 last:pb-0">
      {q.blocking !== undefined && <BlockingBadge blocking={q.blocking} className="mb-1" />}
      <p className="whitespace-pre-wrap">{q.text}</p>
    </li>
  );
}

function BlockingBadge({ blocking, className }: { blocking: boolean; className?: string }) {
  return (
    <Badge tone={blocking ? "warn" : "neutral"} className={className}>
      {blocking ? "Blocking" : "Non-blocking"}
    </Badge>
  );
}

/** One answer box per agent question; the answers go back together as the decision note. */
function QuestionAnswers({ questions, answers, onChange }: { questions: string[]; answers: string[]; onChange: (i: number, v: string) => void }) {
  const done = answers.filter((a) => a.trim()).length;
  return (
    <section aria-label="Questions" className="flex flex-col gap-3">
      <div className="flex items-baseline gap-2">
        <h3 className="text-sm font-semibold">
          {questions.length === 1 ? "Question" : `Questions (${questions.length})`}
        </h3>
        <span className={cx("text-xs tabular-nums", done === questions.length ? "text-ok" : "text-ink-faint")}>
          {done} of {questions.length} answered
        </span>
        <span className="flex-1" />
        <span className="text-xs text-ink-faint">Unanswered questions are left out of the reply.</span>
      </div>
      <ol className="flex flex-col gap-3">
        {questions.map((raw, i) => {
          const q = questionLabel(raw);
          return (
            <li key={i} className="rounded-xl border border-line bg-surface p-4 shadow-card">
              <div className="mb-2.5 flex items-start gap-3">
                <span className="mt-px flex size-5 shrink-0 items-center justify-center rounded-full bg-warn-soft text-[11px] font-semibold text-warn">
                  {i + 1}
                </span>
                <div className="min-w-0 flex-1 text-[14px] leading-relaxed [overflow-wrap:anywhere]">
                  {q.blocking !== undefined && <BlockingBadge blocking={q.blocking} className="mr-2 align-[1px]" />}
                  <span className="whitespace-pre-wrap">{q.text}</span>
                </div>
              </div>
              <textarea
                rows={2}
                aria-label={`Answer to question ${i + 1}`}
                placeholder="Your answer"
                value={answers[i]}
                onChange={(e) => onChange(i, e.target.value)}
              />
            </li>
          );
        })}
      </ol>
    </section>
  );
}

/**
 * Shows a gate's payload as one label/value grid. Scalars render as text, string lists as
 * monospace lines; nested data stays behind a toggle. Fields that repeat the summary are skipped.
 */
function PayloadFacts({ payload, summary }: { payload: Record<string, unknown> | undefined; summary: string }) {
  if (!payload) return null;
  const entries = Object.entries(payload).filter(
    ([k, v]) => v !== undefined && !isInternalId(k) && !(typeof v === "string" && repeatsSummary(v, summary)),
  );
  const facts: [ReactNode, ReactNode][] = [];
  const rest: [string, unknown][] = [];
  for (const [k, v] of entries) {
    if (["string", "number", "boolean"].includes(typeof v)) {
      if (v !== "") facts.push([humanize(k), String(v)]);
    } else if (Array.isArray(v) && v.every((x) => typeof x === "string")) {
      if (v.length)
        facts.push([
          `${humanize(k)} (${v.length})`,
          v.some((x) => /\s/.test(x.trim())) ? (
            <ol className="flex flex-col divide-y divide-line text-[13px] leading-relaxed">
              {v.map((x, i) => (
                <ProseItem key={i} text={x} />
              ))}
            </ol>
          ) : (
            <ul className="flex flex-col gap-1 font-mono text-[12px]">
              {v.map((x, i) => (
                <li key={i} className="break-all">
                  {x}
                </li>
              ))}
            </ul>
          ),
        ]);
    } else rest.push([k, v]);
  }
  if (!facts.length && !rest.length) return null;
  return (
    <div className="flex flex-col gap-3 rounded-lg border border-line bg-surface px-4 py-3">
      {facts.length > 0 && <Facts items={facts} />}
      {rest.length > 0 && (
        <details>
          <summary className="cursor-pointer text-xs text-ink-muted">More details</summary>
          <pre className="log mt-2">{JSON.stringify(Object.fromEntries(rest), null, 2)}</pre>
        </details>
      )}
    </div>
  );
}
