import { memo, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQueries, useQueryClient, type UseQueryResult } from "@tanstack/react-query";
import { api, unwrap } from "../api/client";
import { qk, runKitLogQuery, useCards, useRunKit } from "../api/queries";
import type { RunKit, RunKitLine, RunKitLogs, RunKitService } from "../api/types";
import { StatusDot } from "../components/Badges";
import { previewUrl } from "../components/Evidence";
import { IconAlert, IconBranch, IconExternal, IconPlay, IconRefresh, IconStop, IconTerminal } from "../components/icons";
import { useToast } from "../components/Toast";
import { Badge, Button, Callout, cx, EmptyState, ErrorNote, Loading, Page, PageHeader, Panel, Switch, type Tone } from "../components/ui";
import { useProject, useProjectId } from "../hooks";
import { interleave, kitActive, parseAnsi, type TaggedLine } from "../lib/runkit";

const SETUP = "setup";
const ALL = "__all";

const KIT_TONE: Record<RunKit["state"], Tone> = {
  idle: "neutral",
  preparing: "info",
  setup: "info",
  starting: "info",
  running: "ok",
  failed: "err",
  stopped: "neutral",
};

const SVC_TONE: Record<RunKitService["state"], Tone> = {
  waiting: "neutral",
  starting: "info",
  ready: "ok",
  exited: "warn",
  failed: "err",
  stopped: "neutral",
};

/** The run-target select's value for a run: "default" or the card id. */
const kitTarget = (k: RunKit) => (k.card_id != null ? String(k.card_id) : "default");

/** Stable while no log query changes, so the line memo below holds between unrelated renders. */
const combineLogs = (rs: UseQueryResult<RunKitLogs>[]) => ({
  lines: rs.map((r) => r.data?.lines ?? []),
  loading: rs.some((r) => r.isPending),
});

// Prefix colours for the "All" view, by service position.
const PREFIX = ["text-accent", "text-ok", "text-info", "text-warn", "text-err"];

export function RunPage() {
  const pid = useProjectId()!;
  const project = useProject();
  const kit = useRunKit(pid);
  const cards = useCards(pid);
  const qc = useQueryClient();
  const toast = useToast();
  const [target, setTarget] = useState<string | null>(null);

  const runnable = useMemo(() => (cards.data ?? []).filter((c) => c.worktree_path && !c.is_draft), [cards.data]);
  const k = kit.data;
  const chosen = target ?? (k ? kitTarget(k) : "default");

  const start = useMutation({
    mutationFn: () =>
      unwrap(api.POST("/api/projects/{id}/run", { params: { path: { id: pid } }, body: { card_id: chosen === "default" ? null : Number(chosen) } })),
    onSuccess: (v) => {
      qc.setQueryData(qk.runKit(pid), v);
      qc.invalidateQueries({ queryKey: qk.runKitLogs(pid) });
    },
  });
  const stop = useMutation({
    mutationFn: () => unwrap(api.DELETE("/api/projects/{id}/run", { params: { path: { id: pid } } })),
    onSuccess: (v) => {
      qc.setQueryData(qk.runKit(pid), v);
      toast("Stopped", "ok");
    },
  });

  if (kit.isPending) return <Loading what="run" />;
  if (kit.error) return <ErrorNote error={kit.error} />;
  const active = kitActive(k);
  const sameTarget = k && kitTarget(k) === chosen;

  return (
    <Page wide>
      <PageHeader title="Run" description="Start the app with every service in factory.yaml and follow their logs. Card checks start the same services." />
      <section
        aria-label="Run controls"
        className="flex flex-wrap items-center gap-x-4 gap-y-3 rounded-xl border border-line bg-surface px-3 py-2.5 shadow-card"
      >
        <label className="flex min-w-0 items-center gap-2">
          <IconBranch className="shrink-0 text-ink-faint" />
          <span className="sr-only">What to run</span>
          <select value={chosen} onChange={(e) => setTarget(e.target.value)} className="h-7 w-64 py-0 text-[13px]">
            <option value="default">Default branch ({project?.default_branch ?? "main"})</option>
            {runnable.map((c) => (
              <option key={c.id} value={String(c.id)}>
                {c.key} · {c.title}
              </option>
            ))}
          </select>
        </label>
        <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2.5 gap-y-1 text-[13px] text-ink-muted">
          {k && k.state !== "idle" ? (
            <>
              <Badge tone={KIT_TONE[k.state]}>{k.state}</Badge>
              <span className="truncate font-mono text-[12.5px] text-ink">{k.label}</span>
              {k.commit && <span className="font-mono text-xs text-ink-faint">@ {k.commit}</span>}
              {k.started_at ? <span className="text-xs text-ink-faint">· started {new Date(k.started_at).toLocaleTimeString()}</span> : null}
            </>
          ) : (
            <span className="text-xs text-ink-faint">Not running</span>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-2">
          <Button variant="primary" onClick={() => start.mutate()} disabled={start.isPending}>
            {active && sameTarget ? <IconRefresh /> : <IconPlay />}
            {active && sameTarget ? "Restart" : "Run"}
          </Button>
          <Button onClick={() => stop.mutate()} disabled={!active || stop.isPending}>
            <IconStop /> Stop
          </Button>
        </div>
      </section>
      {start.error && <ErrorNote error={start.error} />}
      {!k || k.state === "idle" ? (
        <EmptyState icon={<IconTerminal size={18} />} title="Nothing running">
          Pick the default branch or a card and press Run. Services come from <code>run.services</code> in{" "}
          <code>.factory/factory.yaml</code>, or <code>preview.start</code> as one service.
        </EmptyState>
      ) : (
        <RunBody pid={pid} kit={k} />
      )}
    </Page>
  );
}

function RunBody({ pid, kit }: { pid: number; kit: RunKit }) {
  const [tab, setTab] = useState<string>(ALL);
  // Every runkit.updated event brings a new kit object; key on the names so they stay the same array.
  const svcKey = kit.services.map((s) => s.name).join("\n");
  const names = useMemo(() => [SETUP, ...(svcKey ? svcKey.split("\n") : [])], [svcKey]);
  const logs = useQueries({ queries: names.map((service) => runKitLogQuery(pid, service)), combine: combineLogs });
  const byName = useMemo(
    () => Object.fromEntries(names.map((n, i) => [n, logs.lines[i] ?? []])) as Record<string, RunKitLine[]>,
    [names, logs.lines],
  );
  const current = names.includes(tab) || tab === ALL ? tab : ALL;

  return (
    <>
      {kit.state === "failed" && kit.error && (
        <Callout tone="err" icon={<IconAlert />}>
          {kit.error}
        </Callout>
      )}
      {kit.services.length > 0 && (
        <section aria-label="Services" className="flex flex-wrap gap-2">
          {kit.services.map((s) => (
            <ServiceChip key={s.name} s={s} isApp={s.name === kit.app} selected={current === s.name} onSelect={() => setTab(s.name)} />
          ))}
        </section>
      )}
      <LogPanel
        tab={current}
        setTab={setTab}
        names={names}
        byName={byName}
        loading={logs.loading}
      />
    </>
  );
}

function ServiceChip({ s, isApp, selected, onSelect }: { s: RunKitService; isApp: boolean; selected: boolean; onSelect: () => void }) {
  const why = s.error || (s.exit_code != null && s.state !== "stopped" ? `exit code ${s.exit_code}` : "");
  return (
    <div
      className={cx(
        "flex items-center gap-2 rounded-lg border bg-surface px-3 py-1.5 text-[13px] shadow-card",
        selected ? "border-accent-line" : "border-line",
      )}
      title={why || undefined}
    >
      <button type="button" onClick={onSelect} className="flex cursor-pointer items-center gap-2">
        <StatusDot tone={SVC_TONE[s.state]} pulse={s.state === "starting"} className={s.state === "waiting" ? "opacity-40" : undefined} />
        <span className="font-medium text-ink">{s.name}</span>
        {isApp && <Badge tone="accent">app</Badge>}
        <span className="text-xs text-ink-faint">{s.state}</span>
        <span className="font-mono text-xs text-ink-faint">:{s.port}</span>
      </button>
      {s.url && s.state === "ready" && (
        <a href={previewUrl(s.port)} target="_blank" rel="noreferrer" className="flex items-center gap-1 text-xs text-accent hover:underline">
          open <IconExternal size={12} />
        </a>
      )}
    </div>
  );
}

function LogPanel({
  tab,
  setTab,
  names,
  byName,
  loading,
}: {
  tab: string;
  setTab: (t: string) => void;
  names: string[];
  byName: Record<string, RunKitLine[]>;
  loading: boolean;
}) {
  const [follow, setFollow] = useState(true);
  const box = useRef<HTMLDivElement>(null);
  const lines: TaggedLine[] = useMemo(
    () =>
      tab === ALL
        ? interleave(names.map((n) => ({ service: n, lines: byName[n] ?? [] })))
        : (byName[tab] ?? []).map((l) => ({ ...l, service: tab })),
    [tab, names, byName],
  );
  const color = (svc: string) => (svc === SETUP ? "text-ink-faint" : PREFIX[(names.indexOf(svc) - 1) % PREFIX.length]);
  const width = Math.max(...names.map((n) => n.length));

  useLayoutEffect(() => {
    if (follow && box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [lines, follow]);

  const onScroll = () => {
    const el = box.current;
    if (!el) return;
    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
    if (atBottom !== follow) setFollow(atBottom);
  };

  return (
    <Panel
      bodyClassName="p-0"
      title={
        <div role="tablist" className="flex flex-wrap gap-1">
          {[ALL, ...names].map((n) => (
            <button
              key={n}
              role="tab"
              type="button"
              aria-selected={tab === n}
              onClick={() => setTab(n)}
              className={cx(
                "h-7 cursor-pointer rounded-md px-2.5 text-[12.5px] font-medium",
                tab === n ? "bg-accent-soft text-accent" : "text-ink-muted hover:bg-subtle hover:text-ink",
              )}
            >
              {n === ALL ? "All" : n}
              <span className="ml-1.5 text-[11px] text-ink-faint">{n === ALL ? "" : (byName[n]?.length ?? 0) || ""}</span>
            </button>
          ))}
        </div>
      }
      actions={
        <Switch checked={follow} onChange={setFollow} label="Follow" title="Scroll to new output as it arrives" />
      }
    >
      <div
        ref={box}
        onScroll={onScroll}
        className="h-[60vh] overflow-auto bg-sunken px-3 py-2 font-mono text-[12px] leading-[1.55] scrollbar-thin"
        role="log"
        aria-live="off"
      >
        {lines.length === 0 ? (
          <p className="text-ink-faint">{loading ? "Loading…" : "No output yet."}</p>
        ) : (
          lines.map((l) => (
            <LogRow key={`${l.service}:${l.seq}`} service={l.service} text={l.text} prefix={tab === ALL ? color(l.service) : null} width={width} />
          ))
        )}
      </div>
    </Panel>
  );
}

/** One log line. Props are primitives (interleave makes new line objects), so memo lets new output parse only the new lines' ANSI codes. */
const LogRow = memo(function LogRow({ service, text, prefix, width }: { service: string; text: string; prefix: string | null; width: number }) {
  return (
    <div className="flex gap-3 whitespace-pre-wrap break-all">
      {prefix !== null && (
        <span className={cx("shrink-0 select-none", prefix)} style={{ width: `${width}ch` }}>
          {service}
        </span>
      )}
      <span className="min-w-0 text-ink">
        {parseAnsi(text).map((sp, i) => (
          <span key={i} className={sp.cls || undefined}>
            {sp.text}
          </span>
        ))}
      </span>
    </div>
  );
});
