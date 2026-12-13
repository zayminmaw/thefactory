import { memo, useEffect, useMemo, useRef, useState } from "react";
import type { RunEvent } from "../api/types";
import { buildSteps, formatCost, summarizeTools, type Step } from "../lib/runEvents";
import { Markdown } from "./Markdown";
import { Chevron, cx } from "./ui";

/** Readable run log: text shown, tool calls folded, result with cost. */
export function RunLog({ events, live }: { events: RunEvent[]; live?: boolean }) {
  const steps = useMemo(() => buildSteps(events), [events]);
  const [raw, setRaw] = useState(false);
  const end = useRef<HTMLDivElement>(null);
  const stick = useRef(true);

  useEffect(() => {
    if (live && stick.current) end.current?.scrollIntoView({ block: "nearest" });
  }, [steps.length, live]);

  return (
    <div
      className="flex max-h-[32rem] flex-col gap-2 overflow-y-auto rounded-lg border border-line bg-canvas p-3 scrollbar-thin"
      onScroll={(e) => {
        const el = e.currentTarget;
        stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
      }}
    >
      <div className="flex items-center justify-between text-xs text-ink-faint">
        <span>{events.length} events</span>
        <label className="flex cursor-pointer items-center gap-1.5">
          <input type="checkbox" checked={raw} onChange={(e) => setRaw(e.target.checked)} /> Raw events
        </label>
      </div>
      {raw ? (
        <pre className="log">{events.map((e) => `${e.seq} ${e.type} ${JSON.stringify(e.payload)}`).join("\n")}</pre>
      ) : steps.length === 0 ? (
        <p className="py-4 text-center text-[13px] text-ink-faint">{live ? "Waiting for output…" : "No output."}</p>
      ) : (
        steps.map((s) => <StepView key={`${s.kind}-${s.seq}`} step={s} />)
      )}
      <div ref={end} />
    </div>
  );
}

// buildSteps returns fresh objects on every new event, so compare by content:
// only the trailing tools/stderr step usually changes.
const StepView = memo(StepViewInner, (a, b) => sameStep(a.step, b.step));

function sameStep(a: Step, b: Step): boolean {
  if (a === b) return true;
  if (a.kind !== b.kind || a.seq !== b.seq) return false;
  switch (a.kind) {
    case "init": {
      const o = b as typeof a;
      return a.model === o.model && sameList(a.skills, o.skills);
    }
    case "text":
      return a.text === (b as typeof a).text;
    case "notice": {
      const o = b as typeof a;
      return a.level === o.level && a.text === o.text;
    }
    case "stderr":
      return sameList(a.lines, (b as typeof a).lines);
    case "tools": {
      const o = b as typeof a;
      return (
        a.calls.length === o.calls.length &&
        a.calls.every((c, i) => {
          const d = o.calls[i];
          return c.seq === d.seq && c.tool === d.tool && c.input === d.input && c.output === d.output;
        })
      );
    }
    case "result": {
      const o = b as typeof a;
      return (
        a.ok === o.ok &&
        a.text === o.text &&
        a.error === o.error &&
        a.costUsd === o.costUsd &&
        a.turns === o.turns &&
        sameList(a.flags, o.flags)
      );
    }
  }
}

function sameList(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((x, i) => x === b[i]);
}

function StepViewInner({ step }: { step: Step }) {
  const [open, setOpen] = useState(false);
  switch (step.kind) {
    case "init":
      return (
        <div className="text-xs text-ink-faint">
          Started{step.model ? ` · ${step.model}` : ""}
          {step.skills.length > 0 && ` · skills: ${step.skills.join(", ")}`}
        </div>
      );
    case "text":
      return (
        <div className="rounded-md bg-surface px-3 py-2 ring-1 ring-line">
          <Markdown source={step.text} />
        </div>
      );
    case "tools":
      return (
        <div className="text-[12px]">
          <button type="button" className="flex w-full cursor-pointer items-center gap-1.5 text-left text-ink-muted hover:text-ink" onClick={() => setOpen(!open)} aria-expanded={open}>
            <Chevron open={open} />
            {step.calls.length} tool call{step.calls.length === 1 ? "" : "s"}: {summarizeTools(step.calls)}
          </button>
          {open && (
            <ol className="mt-1.5 ml-4 flex flex-col gap-2 border-l border-line pl-3">
              {step.calls.map((c) => (
                <li key={c.seq}>
                  <div className="font-mono text-[11.5px] break-all">
                    <b className="font-semibold">{c.tool}</b> {c.input && <span className="text-ink-muted">{c.input}</span>}
                  </div>
                  {c.output !== undefined && c.output !== "" && <pre className="log mt-1 max-h-60 text-[11px]">{c.output}</pre>}
                </li>
              ))}
            </ol>
          )}
        </div>
      );
    case "notice":
      return (
        <div className={cx("rounded-md px-3 py-1.5 text-[12px]", step.level === "warn" ? "bg-warn-soft text-warn" : "bg-info-soft text-info")}>
          {step.text}
        </div>
      );
    case "stderr":
      return (
        <div className="text-[12px]">
          <button type="button" className="flex cursor-pointer items-center gap-1.5 text-warn" onClick={() => setOpen(!open)} aria-expanded={open}>
            <Chevron open={open} className="text-warn" />
            stderr ({step.lines.length} line{step.lines.length === 1 ? "" : "s"})
          </button>
          {open && <pre className="log mt-1 text-[11px]">{step.lines.join("\n")}</pre>}
        </div>
      );
    case "result":
      return (
        <div className={cx("rounded-md border px-3 py-2 text-[13px]", step.ok ? "border-ok/25 bg-ok-soft" : "border-err/25 bg-err-soft")}>
          <div className="mb-1 text-[12px] text-ink-muted">
            <b className={step.ok ? "text-ok" : "text-err"}>{step.ok ? "Finished" : "Failed"}</b>
            {step.turns !== undefined && ` · ${step.turns} turns`}
            {step.costUsd !== undefined && ` · ${formatCost(step.costUsd)}`}
            {step.flags.length > 0 && ` · ${step.flags.join(", ")}`}
          </div>
          {step.error && <div className="text-err">{step.error}</div>}
          {step.text && <Markdown source={step.text} />}
        </div>
      );
  }
}
