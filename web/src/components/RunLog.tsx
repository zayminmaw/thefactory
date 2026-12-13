import { memo, useEffect, useMemo, useRef, useState } from "react";
import type { RunEvent } from "../api/types";
import { buildSteps, formatCost, summarizeTools, type Step } from "../lib/runEvents";
import { Markdown } from "./Markdown";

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
      className="runlog"
      onScroll={(e) => {
        const el = e.currentTarget;
        stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
      }}
    >
      <div className="runlog-tools">
        <span className="muted">{events.length} events</span>
        <label className="check">
          <input type="checkbox" checked={raw} onChange={(e) => setRaw(e.target.checked)} /> raw events
        </label>
      </div>
      {raw ? (
        <pre className="log">{events.map((e) => `${e.seq} ${e.type} ${JSON.stringify(e.payload)}`).join("\n")}</pre>
      ) : steps.length === 0 ? (
        <p className="muted">{live ? "Waiting for output…" : "No output."}</p>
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
        <div className="step step-init muted">
          Started{step.model ? ` · ${step.model}` : ""}
          {step.skills.length > 0 && ` · skills: ${step.skills.join(", ")}`}
        </div>
      );
    case "text":
      return (
        <div className="step step-text">
          <Markdown source={step.text} />
        </div>
      );
    case "tools":
      return (
        <div className="step step-tools">
          <button className="fold" onClick={() => setOpen(!open)} aria-expanded={open}>
            <span className="caret">{open ? "▾" : "▸"}</span>
            {step.calls.length} tool call{step.calls.length === 1 ? "" : "s"}: {summarizeTools(step.calls)}
          </button>
          {open && (
            <ol className="tool-calls">
              {step.calls.map((c) => (
                <li key={c.seq}>
                  <div className="mono">
                    <b>{c.tool}</b> {c.input && <span className="muted">{c.input}</span>}
                  </div>
                  {c.output !== undefined && c.output !== "" && <pre className="log small">{c.output}</pre>}
                </li>
              ))}
            </ol>
          )}
        </div>
      );
    case "notice":
      return <div className={`step step-notice notice-${step.level}`}>{step.text}</div>;
    case "stderr":
      return (
        <div className="step step-stderr">
          <button className="fold" onClick={() => setOpen(!open)} aria-expanded={open}>
            <span className="caret">{open ? "▾" : "▸"}</span>
            stderr ({step.lines.length} line{step.lines.length === 1 ? "" : "s"})
          </button>
          {open && <pre className="log small">{step.lines.join("\n")}</pre>}
        </div>
      );
    case "result":
      return (
        <div className={`step step-result ${step.ok ? "ok" : "fail"}`}>
          <div>
            <b>{step.ok ? "Finished" : "Failed"}</b>
            {step.turns !== undefined && ` · ${step.turns} turns`}
            {step.costUsd !== undefined && ` · ${formatCost(step.costUsd)}`}
            {step.flags.length > 0 && ` · ${step.flags.join(", ")}`}
          </div>
          {step.error && <div className="error-text">{step.error}</div>}
          {step.text && <Markdown source={step.text} />}
        </div>
      );
  }
}
