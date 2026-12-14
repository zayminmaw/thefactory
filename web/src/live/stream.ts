import { useEffect, useState } from "react";
import { useQueryClient, type QueryClient, type QueryKey } from "@tanstack/react-query";
import { qk } from "../api/queries";
import type {
  Artifact,
  Backend,
  Card,
  Gate,
  LiveCardDeleted,
  LiveIdeaUpdate,
  LiveRunEvent,
  Project,
  Run,
  RunEvent,
  RunKit,
  RunKitLogs,
  StreamEvent,
  ThreadMessage,
} from "../api/types";
import { liveToRunEvent, mergeRunEvents } from "../lib/runEvents";
import { mergeKitLines } from "../lib/runkit";
import { notifyNeedsYou } from "./notify";

/** Latest run per card, learned from run.updated and runs lists (the Card schema has no backend field). */
export const latestRunKey = ["latestRun"] as const;
export type LatestRuns = Record<number, Pick<Run, "id" | "backend" | "role" | "status">>;

export function rememberRun(qc: QueryClient, run: Run) {
  if (run.card_id == null) return;
  const cardId = run.card_id;
  qc.setQueryData<LatestRuns>(latestRunKey, (old = {}) => {
    const prev = old[cardId];
    if (prev && prev.id > run.id) return old;
    return { ...old, [cardId]: { id: run.id, backend: run.backend, role: run.role, status: run.status } };
  });
}

function upsert<T extends { id: number }>(list: T[] | undefined, item: T, sort?: (a: T, b: T) => number) {
  if (!list) return list;
  const i = list.findIndex((x) => x.id === item.id);
  const next = i >= 0 ? list.map((x) => (x.id === item.id ? item : x)) : [...list, item];
  return sort ? next.sort(sort) : next;
}

function findCard(qc: QueryClient, id: number): Card | undefined {
  const direct = qc.getQueryData<Card>(qk.card(id));
  if (direct) return direct;
  for (const [, list] of qc.getQueriesData<Card[]>({ queryKey: ["cards"] })) {
    const c = list?.find((x) => x.id === id);
    if (c) return c;
  }
  return undefined;
}

/**
 * Invalidations triggered by stream events are batched: keys collect per client
 * and flush once per window, so a burst of events refetches each query once.
 * Cache writes (setQueryData) stay immediate.
 */
const INVALIDATE_WINDOW_MS = 250;
const pendingInvalidations = new WeakMap<QueryClient, { keys: Map<string, QueryKey>; timer: ReturnType<typeof setTimeout> }>();

function scheduleInvalidate(qc: QueryClient, queryKey: QueryKey) {
  let batch = pendingInvalidations.get(qc);
  if (!batch) {
    const keys = new Map<string, QueryKey>();
    const timer = setTimeout(() => {
      pendingInvalidations.delete(qc);
      for (const key of keys.values()) qc.invalidateQueries({ queryKey: key });
    }, INVALIDATE_WINDOW_MS);
    batch = { keys, timer };
    pendingInvalidations.set(qc, batch);
  }
  batch.keys.set(JSON.stringify(queryKey), queryKey);
}

/** Applies one stream event to the query cache. Exported for tests and reuse. */
export function applyStreamEvent(qc: QueryClient, ev: StreamEvent) {
  const data = ev.data as unknown;
  switch (ev.type) {
    case "hello":
      return; // handled by useLiveStream (resync on reconnect)
    case "card.updated": {
      const card = data as Card;
      const prev = findCard(qc, card.id);
      qc.setQueryData<Card[]>(qk.cards(card.project_id), (l) => upsert(l, card));
      qc.setQueryData<Card>(qk.card(card.id), card);
      if (card.column === "needs_you" && prev && prev.column !== "needs_you") notifyNeedsYou(card);
      if (card.is_draft || prev?.is_draft) scheduleInvalidate(qc, ["idea"]);
      return;
    }
    case "card.deleted": {
      const { id } = data as LiveCardDeleted;
      qc.setQueriesData<Card[]>({ queryKey: ["cards"] }, (l) => l?.filter((c) => c.id !== id));
      qc.removeQueries({ queryKey: qk.card(id) });
      return;
    }
    case "run.event": {
      const live = data as LiveRunEvent;
      if (!live?.event) return;
      const re = liveToRunEvent(live);
      // Append only to histories already loaded; an unloaded run fetches its full history when opened.
      qc.setQueryData<RunEvent[]>(qk.runEvents(live.run_id), (l) => (l ? mergeRunEvents(l, [re]) : l));
      return;
    }
    case "run.updated": {
      const run = data as Run;
      rememberRun(qc, run);
      if (run.card_id != null) {
        const cardId = run.card_id;
        qc.setQueryData<Run[]>(qk.runs(cardId), (l) => {
          if (!l) return l;
          return l.some((r) => r.id === run.id) ? l.map((r) => (r.id === run.id ? run : r)) : [run, ...l];
        });
        if (run.status !== "running") {
          scheduleInvalidate(qc, qk.diff(cardId));
          scheduleInvalidate(qc, qk.metrics(run.project_id));
        }
      }
      return;
    }
    case "backend.status": {
      if (Array.isArray(data)) {
        qc.setQueryData<Backend[]>(qk.backends, [...(data as Backend[])].sort((a, b) => a.name.localeCompare(b.name)));
      } else if (data && typeof data === "object" && "name" in data) {
        qc.setQueryData<Backend[]>(qk.backends, (l) => {
          const b = data as Backend;
          if (!l) return l;
          return l.some((x) => x.name === b.name) ? l.map((x) => (x.name === b.name ? b : x)) : [...l, b];
        });
      }
      return;
    }
    case "gate.updated": {
      const gate = data as Gate;
      const byAge = (a: Gate, b: Gate) => a.opened_at - b.opened_at || a.id - b.id;
      for (const key of [qk.gates(gate.project_id), qk.gates(undefined)]) {
        qc.setQueryData<Gate[]>(key, (l) => {
          if (!l) return l;
          if (gate.status === "open") return upsert(l, gate, byAge);
          return l.filter((g) => g.id !== gate.id);
        });
      }
      scheduleInvalidate(qc, qk.setup(gate.project_id));
      return;
    }
    case "project.updated": {
      const p = data as Project;
      qc.setQueryData<Project[]>(qk.projects, (l) => upsert(l, p));
      scheduleInvalidate(qc, qk.setup(p.id));
      return;
    }
    case "project.deleted": {
      const { id } = data as { id: number };
      qc.setQueryData<Project[]>(qk.projects, (l) => l?.filter((p) => p.id !== id));
      // The server may reuse the project's (and its cards') ids, so drop every
      // per-project cache rather than leave data a new project could pick up.
      const global = new Set<unknown>([qk.projects[0], qk.sources[0], qk.backends[0], qk.settings[0]]);
      qc.removeQueries({ predicate: (q) => !global.has(q.queryKey[0]) });
      return;
    }
    case "idea.updated": {
      const u = data as LiveIdeaUpdate;
      const id = u?.session?.id;
      if (id) scheduleInvalidate(qc, qk.idea(id));
      return;
    }
    case "thread.message": {
      const m = data as ThreadMessage;
      qc.setQueryData<ThreadMessage[]>(qk.thread(m.card_id), (l) => upsert(l, m));
      return;
    }
    case "runkit.updated": {
      const k = data as RunKit;
      const prev = qc.getQueryData<RunKit>(qk.runKit(k.project_id));
      qc.setQueryData<RunKit>(qk.runKit(k.project_id), k);
      // A new run starts with empty logs.
      if (prev && prev.run_id !== k.run_id) qc.invalidateQueries({ queryKey: qk.runKitLogs(k.project_id) });
      return;
    }
    case "runkit.log": {
      const live = data as RunKitLogs;
      if (ev.project_id == null || !live?.service) return;
      const key = qk.runKitLog(ev.project_id, live.service);
      const next = mergeKitLines(qc.getQueryData<RunKitLogs>(key), live);
      if (next === "refetch") scheduleInvalidate(qc, key);
      else if (next) qc.setQueryData<RunKitLogs>(key, next);
      return;
    }
    case "artifact.created": {
      const a = data as Artifact;
      if (a.card_id != null) {
        qc.setQueryData<Artifact[]>(qk.artifacts(a.card_id), (l) => upsert(l, a));
        scheduleInvalidate(qc, qk.diff(a.card_id));
      }
      return;
    }
  }
}

export type StreamStatus = "connecting" | "live" | "down";

/** One EventSource for the whole app. The board never polls. */
export function useLiveStream(): StreamStatus {
  const qc = useQueryClient();
  const [status, setStatus] = useState<StreamStatus>("connecting");
  useEffect(() => {
    const es = new EventSource("/api/stream");
    let opens = 0;
    es.onopen = () => {
      setStatus("live");
      // EventSource reconnects by itself; after a gap anything may have changed.
      if (++opens > 1) qc.invalidateQueries();
    };
    es.onerror = () => setStatus(es.readyState === EventSource.CLOSED ? "down" : "connecting");
    es.onmessage = (msg) => {
      let ev: StreamEvent;
      try {
        ev = JSON.parse(msg.data);
      } catch (err) {
        // The server sends only JSON, so this is a bug; refetch rather than
        // let the board go stale on a lost event.
        console.warn("unreadable stream event", err, msg.data);
        qc.invalidateQueries();
        return;
      }
      if (ev && typeof ev.type === "string") applyStreamEvent(qc, ev);
    };
    return () => es.close();
  }, [qc]);
  return status;
}
