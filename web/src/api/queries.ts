import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "./client";
import type { Card, CardPatch, Gate, GateDecision, Project, ProjectPatch } from "./types";

/** Query keys. live/stream.ts writes into these from SSE events. */
export const qk = {
  projects: ["projects"] as const,
  sources: ["sources"] as const,
  project: (id: number) => ["project", id] as const,
  cards: (projectId: number) => ["cards", projectId] as const,
  card: (id: number) => ["card", id] as const,
  thread: (cardId: number) => ["thread", cardId] as const,
  cardEvents: (cardId: number) => ["cardEvents", cardId] as const,
  runs: (cardId: number) => ["runs", cardId] as const,
  runEvents: (runId: number) => ["runEvents", runId] as const,
  artifacts: (cardId: number) => ["artifacts", cardId] as const,
  artifact: (id: number) => ["artifact", id] as const,
  diff: (cardId: number) => ["diff", cardId] as const,
  gates: (projectId?: number) => ["gates", projectId ?? "all"] as const,
  backends: ["backends"] as const,
  settings: ["settings"] as const,
  setup: (projectId: number) => ["setup", projectId] as const,
  metrics: (projectId: number) => ["metrics", projectId] as const,
  runKit: (projectId: number) => ["runKit", projectId] as const,
  runKitLogs: (projectId: number) => ["runKitLog", projectId] as const,
  runKitLog: (projectId: number, service: string) => ["runKitLog", projectId, service] as const,
  idea: (id: number) => ["idea", id] as const,
  attachments: (cardId: number) => ["attachments", cardId] as const,
  remoteAll: ["remote"] as const,
  remote: (projectId: number) => ["remote", projectId] as const,
  cardPR: (cardId: number) => ["cardPR", cardId] as const,
  githubToken: ["githubToken"] as const,
};

const id = (n: number) => ({ params: { path: { id: n } } });

/** Repos in the mounted source folder. Refetched each time the picker opens, since the folder changes outside the factory. */
export function useSources() {
  return useQuery({ queryKey: qk.sources, queryFn: () => unwrap(api.GET("/api/sources")), staleTime: 0, refetchOnMount: "always" });
}

export function useProjects() {
  return useQuery({ queryKey: qk.projects, queryFn: () => unwrap(api.GET("/api/projects")) });
}

export function useCards(projectId: number | undefined) {
  return useQuery({
    queryKey: qk.cards(projectId ?? 0),
    queryFn: () => unwrap(api.GET("/api/projects/{id}/cards", id(projectId!))),
    enabled: !!projectId,
  });
}

export function useCard(cardId: number | undefined) {
  return useQuery({
    queryKey: qk.card(cardId ?? 0),
    queryFn: () => unwrap(api.GET("/api/cards/{id}", id(cardId!))),
    enabled: !!cardId,
  });
}

export function useThread(cardId: number) {
  return useQuery({
    queryKey: qk.thread(cardId),
    queryFn: () => unwrap(api.GET("/api/cards/{id}/thread", id(cardId))),
  });
}

export function useRuns(cardId: number, enabled = true) {
  return useQuery({
    queryKey: qk.runs(cardId),
    enabled,
    queryFn: () => unwrap(api.GET("/api/cards/{id}/runs", id(cardId))),
  });
}

export function useArtifacts(cardId: number | null | undefined) {
  return useQuery({
    queryKey: qk.artifacts(cardId ?? 0),
    queryFn: () => unwrap(api.GET("/api/cards/{id}/artifacts", id(cardId!))),
    enabled: !!cardId,
  });
}

export function useArtifact(artifactId: number | undefined) {
  return useQuery({
    queryKey: qk.artifact(artifactId ?? 0),
    queryFn: () => unwrap(api.GET("/api/artifacts/{id}", id(artifactId!))),
    enabled: !!artifactId,
    staleTime: Infinity, // artifacts are immutable once written
  });
}

export function useDiff(cardId: number | null | undefined) {
  return useQuery({
    queryKey: qk.diff(cardId ?? 0),
    queryFn: () => unwrap(api.GET("/api/cards/{id}/diff", id(cardId!))),
    enabled: !!cardId,
  });
}

export function useGates(projectId: number | undefined) {
  return useQuery({
    queryKey: qk.gates(projectId),
    queryFn: () =>
      unwrap(api.GET("/api/gates", { params: { query: projectId ? { project_id: projectId } : {} } })),
  });
}

export function useBackends() {
  return useQuery({ queryKey: qk.backends, queryFn: () => unwrap(api.GET("/api/backends")) });
}

export function useSettings() {
  return useQuery({ queryKey: qk.settings, queryFn: () => unwrap(api.GET("/api/settings")) });
}

export function useSetup(projectId: number | undefined) {
  return useQuery({
    queryKey: qk.setup(projectId ?? 0),
    queryFn: () => unwrap(api.GET("/api/projects/{id}/setup", id(projectId!))),
    enabled: !!projectId,
  });
}

export function useMetrics(projectId: number | undefined) {
  return useQuery({
    queryKey: qk.metrics(projectId ?? 0),
    queryFn: () => unwrap(api.GET("/api/projects/{id}/metrics", id(projectId!))),
    enabled: !!projectId,
  });
}

/** The project's run on the Run page; kept live by runkit.updated events. */
export function useRunKit(projectId: number) {
  return useQuery({
    queryKey: qk.runKit(projectId),
    queryFn: () => unwrap(api.GET("/api/projects/{id}/run", id(projectId))),
  });
}

/** Query options for one log of the current run (a service, or "setup"); runkit.log events append to it. */
export function runKitLogQuery(projectId: number, service: string) {
  return {
    queryKey: qk.runKitLog(projectId, service),
    queryFn: () => unwrap(api.GET("/api/projects/{id}/run/logs", { params: { path: { id: projectId }, query: { service } } })),
  };
}

export function useIdea(sessionId: number | undefined) {
  return useQuery({
    queryKey: qk.idea(sessionId ?? 0),
    queryFn: () => unwrap(api.GET("/api/ideas/{id}", id(sessionId!))),
    enabled: !!sessionId,
  });
}

/** Loads a run's full event history, page by page (GET /api/runs/{id}/events?after=). */
export async function fetchAllRunEvents(runId: number, pageSize = 500) {
  const all: Awaited<ReturnType<typeof fetchPage>> = [];
  async function fetchPage(after: number) {
    return unwrap(
      api.GET("/api/runs/{id}/events", {
        params: { path: { id: runId }, query: { after, limit: pageSize } },
      }),
    );
  }
  let after = 0;
  for (let i = 0; i < 200; i++) {
    const page = await fetchPage(after);
    all.push(...page);
    if (page.length < pageSize) break;
    after = page[page.length - 1].seq;
  }
  return all;
}

export function useRunEvents(runId: number | undefined) {
  return useQuery({
    queryKey: qk.runEvents(runId ?? 0),
    queryFn: () => fetchAllRunEvents(runId!),
    enabled: !!runId,
  });
}

export interface DecideGateVars extends GateDecision {
  id: number;
  approve: boolean;
}

/**
 * POSTs approve or reject for a gate. On success a decided gate leaves the
 * cached gate lists (the stream's gate.updated does the same), then the
 * caller's onSuccess runs.
 */
export function useDecideGate<V extends DecideGateVars = DecideGateVars>(opts?: {
  onSuccess?: (gate: Gate, vars: V) => void;
  meta?: Record<string, unknown>;
}) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id: gateId, approve, action = "", note = "" }: V) =>
      unwrap(
        api.POST(approve ? "/api/gates/{id}/approve" : "/api/gates/{id}/reject", {
          params: { path: { id: gateId } },
          body: { action, note },
        }),
      ),
    onSuccess: (g, vars) => {
      for (const key of [qk.gates(g.project_id), qk.gates(undefined)])
        qc.setQueryData<Gate[]>(key, (l) => (g.status === "open" ? l : l?.filter((x) => x.id !== g.id)));
      opts?.onSuccess?.(g, vars);
    },
    meta: opts?.meta,
  });
}

/** PATCH a project and put the result in the cached project list; setup refetches, and remote too when repo_url changed. */
export function usePatchProject(projectId: number, opts?: { onSuccess?: (p: Project, body: ProjectPatch) => void }) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: ProjectPatch) => unwrap(api.PATCH("/api/projects/{id}", { params: { path: { id: projectId } }, body })),
    onSuccess: (proj, body) => {
      qc.setQueryData<Project[]>(qk.projects, (l) => l?.map((x) => (x.id === proj.id ? proj : x)));
      qc.invalidateQueries({ queryKey: qk.setup(projectId) });
      // The remote view reads gitd; only a new remote changes it.
      if (body.repo_url !== undefined) qc.invalidateQueries({ queryKey: qk.remote(projectId) });
      opts?.onSuccess?.(proj, body);
    },
  });
}

/** PATCH a card and put the result in the card and card-list caches. */
export function usePatchCard(opts?: { onSuccess?: (c: Card) => void }) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, body }: { id: number; body: CardPatch }) =>
      unwrap(api.PATCH("/api/cards/{id}", { params: { path: { id } }, body })),
    onSuccess: (c) => {
      qc.setQueryData(qk.card(c.id), c);
      qc.setQueryData<Card[]>(qk.cards(c.project_id), (l) => l?.map((x) => (x.id === c.id ? c : x)));
      opts?.onSuccess?.(c);
    },
  });
}

/** A card's images, oldest first. */
export function useCardAttachments(cardId: number) {
  return useQuery({ queryKey: qk.attachments(cardId), queryFn: () => unwrap(api.GET("/api/cards/{id}/attachments", id(cardId))) });
}

/** Where the project pushes, its folder's origin and the GitHub token's state (docs/github.md). */
export function useRemote(projectId: number) {
  return useQuery({ queryKey: qk.remote(projectId), queryFn: () => unwrap(api.GET("/api/projects/{id}/remote", id(projectId))) });
}

/** The pre-filled "open a pull request" link for a pushed card the factory opened no PR for. Keyed on the pushed commit. */
export function useCardPR(cardId: number, pushedSHA: string, enabled: boolean) {
  return useQuery({
    queryKey: [...qk.cardPR(cardId), pushedSHA],
    enabled,
    queryFn: () => unwrap(api.GET("/api/cards/{id}/pr", id(cardId))),
  });
}

export function useGitHubToken() {
  return useQuery({ queryKey: qk.githubToken, queryFn: () => unwrap(api.GET("/api/github/token")) });
}
