import { useState } from "react";
import { useNavigate } from "react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, ApiError, unwrap } from "../api/client";
import { qk, useDecideGate, usePatchProject, useSetup } from "../api/queries";
import type { Project, Setup } from "../api/types";
import { MergingPanel, RemotePanel } from "../components/GitHub";
import { IconAlert, IconRefresh } from "../components/icons";
import { Modal } from "../components/Modal";
import { Badge, Button, Callout, cx, ErrorNote, Facts, Loading, Page, PageHeader, Panel, Tabs } from "../components/ui";
import { useToast } from "../components/Toast";
import { useProjectId, useTabParam } from "../hooks";
import { dateTime, humanize } from "../lib/format";

export function SetupPage() {
  const pid = useProjectId()!;
  const setup = useSetup(pid);
  if (setup.isPending) return <Loading what="setup" />;
  if (setup.error) return <ErrorNote error={setup.error} />;
  return <SetupView key={pid} pid={pid} setup={setup.data} />;
}

const SETUP_TABS = ["overview", "files", "hooks", "scan"] as const;
type SetupTab = (typeof SETUP_TABS)[number];

function SetupView({ pid, setup }: { pid: number; setup: Setup }) {
  const qc = useQueryClient();
  const [tab, setTab] = useTabParam<SetupTab>(SETUP_TABS);
  const toast = useToast();
  const [files, setFiles] = useState<Record<string, string>>(() => ({ ...setup.files }));
  const [base, setBase] = useState(setup.files);
  // Pick up server changes to files the user has not edited.
  if (setup.files !== base) {
    setBase(setup.files);
    setFiles((cur) => {
      const next = { ...setup.files };
      for (const [k, v] of Object.entries(cur)) if (base[k] !== v) next[k] = v;
      return next;
    });
  }
  const paths = Object.keys(files).sort((a, b) => (a === "factory.yaml" ? -1 : b === "factory.yaml" ? 1 : a.localeCompare(b)));
  const dirty = paths.some((p) => files[p] !== setup.files[p]);
  const p = setup.project;

  const save = useMutation({
    mutationFn: () => unwrap(api.PUT("/api/projects/{id}/setup", { params: { path: { id: pid } }, body: { files } })),
    onSuccess: (s) => {
      qc.setQueryData(qk.setup(pid), s);
      toast("Setup saved", "ok");
    },
  });
  const baseline = useMutation({
    mutationFn: () => unwrap(api.POST("/api/projects/{id}/baseline", { params: { path: { id: pid } } })),
    onSuccess: () => toast("Baseline CI started", "ok"),
  });
  const onboard = useMutation({
    mutationFn: () => unwrap(api.POST("/api/projects/{id}/onboard", { params: { path: { id: pid } } })),
    onSuccess: () => toast("Onboarding scan started", "ok"),
  });
  const librarian = useMutation({
    mutationFn: () => unwrap(api.POST("/api/projects/{id}/librarian", { params: { path: { id: pid } } })),
    onSuccess: (c) => toast(`Librarian card ${c.key} created`, "ok"),
  });
  const patch = usePatchProject(pid);
  const decide = useDecideGate({
    onSuccess: (_g, { approve }) => {
      toast(approve ? "Setup approved; the setup branch will be pushed" : "Setup rejected", "ok");
      qc.invalidateQueries({ queryKey: qk.setup(pid) });
    },
  });

  return (
    <Page>
      <PageHeader
        title="Project setup"
        meta={<Badge tone={p.status === "ready" ? "ok" : p.status === "error" ? "err" : "info"}>{p.status}</Badge>}
        description={`How the factory works with ${p.name}: the onboarding scan, the setup files in .factory/, and the baseline CI run every card is measured against.`}
        actions={
          <>
            <Button onClick={() => onboard.mutate()} disabled={onboard.isPending}>
              <IconRefresh size={14} /> Re-run onboarding scan
            </Button>
            <Button onClick={() => librarian.mutate()} disabled={librarian.isPending} title="Ask the Librarian to propose memory updates">
              Run Librarian
            </Button>
          </>
        }
      />

      {setup.gate_id != null && (
        <Callout tone="accent" icon={<IconAlert />}>
          <b className="font-semibold">The setup files are waiting for your approval.</b> Approving commits them on the setup card's{" "}
          <span className="font-mono">factory/</span> branch and pushes it (high tier, because it touches <span className="font-mono">.factory/</span>). Save
          any edits first.
          <div className="mt-3 flex gap-2">
            <Button variant="primary" onClick={() => decide.mutate({ id: setup.gate_id!, approve: true })} disabled={decide.isPending || dirty}>
              Approve setup
            </Button>
            <Button variant="danger-ghost" onClick={() => decide.mutate({ id: setup.gate_id!, approve: false })} disabled={decide.isPending}>
              Reject
            </Button>
            {tab !== "files" && (
              <Button variant="ghost" onClick={() => setTab("files")}>
                Review the setup files
              </Button>
            )}
          </div>
        </Callout>
      )}

      <Tabs
        className="-mt-2"
        value={tab}
        onChange={setTab}
        tabs={[
          { id: "overview", label: "Overview" },
          {
            id: "files",
            label: (
              <>
                Setup files
                {paths.length > 0 && <span className="text-[11px] text-ink-faint">{paths.length}</span>}
                {dirty && <Badge tone="warn">edited</Badge>}
              </>
            ),
          },
          {
            id: "hooks",
            label: (
              <>
                Hooks and MCP
                {(setup.hooks_found?.length ?? 0) > 0 && (
                  <span className={cx("text-[11px]", p.settings.hooks_confirmed ? "text-ink-faint" : "font-semibold text-warn")}>{setup.hooks_found!.length}</span>
                )}
              </>
            ),
          },
          { id: "scan", label: "Onboarding scan" },
        ]}
      />

      {tab === "overview" && (
        <>
          <div className="grid grid-cols-1 items-start gap-4 lg:grid-cols-3">
            <Panel title="Repository" className="lg:col-span-2">
              <Facts
                items={[
                  ["Source", <span className="font-mono text-xs break-all">{p.repo_url || p.source_path}</span>],
                  ["Default branch", <span className="font-mono text-xs">{p.default_branch}</span>],
                  ["Factory clone", <span className="font-mono text-xs break-all">{p.clone_path}</span>],
                  ["Card keys", <span className="font-mono text-xs">{p.key_prefix}-1, {p.key_prefix}-2, …</span>],
                  ["Greenfield", p.settings.greenfield ? "yes" : "no"],
                ]}
              />
            </Panel>

            <Panel
              title="Baseline CI"
              actions={
                <Button size="xs" onClick={() => baseline.mutate()} disabled={baseline.isPending}>
                  <IconRefresh size={12} /> Run again
                </Button>
              }
            >
              <div className="flex items-center gap-3">
                <span
                  className={cx(
                    "flex size-10 items-center justify-center rounded-full text-lg font-semibold",
                    setup.baseline_green ? "bg-ok-soft text-ok" : "bg-err-soft text-err",
                  )}
                >
                  {setup.baseline_green ? "✓" : "!"}
                </span>
                <div>
                  <div className={cx("text-sm font-semibold", setup.baseline_green ? "text-ok" : "text-err")}>
                    {setup.baseline_green ? "Green" : "Not green"}
                  </div>
                  {p.settings.baseline_at ? <div className="text-xs text-ink-faint">{dateTime(p.settings.baseline_at)}</div> : null}
                </div>
              </div>
              {!setup.baseline_green && (
                <p className="mt-3 text-xs text-ink-muted">While the baseline is red, a “Fix baseline” card sits at the top of Ready and nothing else is dispatched.</p>
              )}
              {setup.baseline_log && (
                <details className="mt-3" open={!setup.baseline_green}>
                  <summary className="cursor-pointer text-xs font-medium text-ink-muted">Log</summary>
                  <pre className="log mt-2">{setup.baseline_log}</pre>
                </details>
              )}
            </Panel>
          </div>

          <div className="grid grid-cols-1 items-start gap-4 lg:grid-cols-2">
            <RemotePanel project={p} />
            <MergingPanel project={p} />
          </div>

          <DangerZone project={p} />
        </>
      )}

      {tab === "hooks" && (
        <Panel title="Hooks and MCP servers" description="Found in the repo. These run without a prompt whenever an agent starts here.">
          {setup.hooks_found?.length ? (
            <div className="flex flex-col gap-3">
              <ul className="flex flex-col gap-1 rounded-lg border border-line bg-canvas p-3 font-mono text-xs">
                {setup.hooks_found.map((h) => (
                  <li key={h}>{h}</li>
                ))}
              </ul>
              <label className={cx("flex items-center gap-2 text-[13px]", !p.settings.hooks_confirmed && "text-warn")}>
                <input
                  type="checkbox"
                  checked={p.settings.hooks_confirmed}
                  disabled={patch.isPending}
                  onChange={(e) => patch.mutate({ hooks_confirmed: e.target.checked })}
                />
                I trust these hooks; let agents run with them
              </label>
            </div>
          ) : (
            <p className="text-[13px] text-ink-faint">None found.</p>
          )}
        </Panel>
      )}

      {tab === "files" && (
        <Panel
          title="Setup files"
          description="Drafted by the onboarding scan into .factory/. They reach your repo only through the setup approval."
          actions={
            paths.length > 0 && (
              <>
                {dirty && (
                  <Button variant="ghost" onClick={() => setFiles({ ...setup.files })}>
                    Discard edits
                  </Button>
                )}
                <Button variant="primary" disabled={!dirty || save.isPending} onClick={() => save.mutate()}>
                  Save
                </Button>
              </>
            )
          }
        >
          {paths.length === 0 ? (
            <p className="text-[13px] text-ink-faint">No drafts yet; the onboarding scan writes them.</p>
          ) : (
            <div className="flex flex-col gap-4">
              {paths.map((path) => (
                <label key={path} className="flex flex-col gap-1.5">
                  <span className="flex items-center gap-2 font-mono text-xs text-ink-muted">
                    .factory/{path}
                    {files[path] !== setup.files[path] && <Badge tone="warn">edited</Badge>}
                  </span>
                  <textarea
                    className="font-mono text-[12px] leading-relaxed"
                    rows={Math.min(30, Math.max(6, (files[path] ?? "").split("\n").length + 1))}
                    value={files[path] ?? ""}
                    onChange={(e) => setFiles({ ...files, [path]: e.target.value })}
                    spellCheck={false}
                  />
                </label>
              ))}
            </div>
          )}
        </Panel>
      )}

      {tab === "scan" && (
        <Panel title="Onboarding scan" description="What the scan learned about the repo.">
          {setup.onboarding ? <Onboarding data={setup.onboarding} /> : <p className="text-[13px] text-ink-faint">No scan results yet.</p>}
        </Panel>
      )}
    </Page>
  );
}

function DangerZone({ project }: { project: Project }) {
  const [open, setOpen] = useState(false);
  return (
    <Panel title="Danger zone" className="border-err/30">
      <div className="flex flex-wrap items-center gap-3">
        <p className="flex-1 text-[13px] text-ink-muted">
          Remove {project.name} from the factory: its board, cards, runs and the factory&apos;s own clone. Your repo and any branches already pushed stay as
          they are.
        </p>
        <Button variant="danger-ghost" onClick={() => setOpen(true)}>
          Remove project…
        </Button>
      </div>
      {open && <RemoveProjectDialog project={project} onClose={() => setOpen(false)} />}
    </Panel>
  );
}

function RemoveProjectDialog({ project, onClose }: { project: Project; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const navigate = useNavigate();
  const [typed, setTyped] = useState("");
  const remove = useMutation({
    meta: { toastError: false }, // shown in the dialog
    mutationFn: (force: boolean) =>
      unwrap(api.DELETE("/api/projects/{id}", { params: { path: { id: project.id }, query: force ? { force: "1" } : {} } })),
    onSuccess: () => {
      qc.setQueryData<Project[]>(qk.projects, (l) => l?.filter((x) => x.id !== project.id));
      toast(`${project.name} removed`, "ok");
      navigate("/");
    },
  });
  const busy = remove.error instanceof ApiError && remove.error.status === 409;
  const matches = typed.trim() === project.name;
  return (
    <Modal title={`Remove ${project.name}?`} description="This can't be undone. Add the repo again to start over." onClose={onClose}>
      <div className="flex flex-col gap-4 text-[13px]">
        <div className="grid gap-3 sm:grid-cols-2">
          <div>
            <div className="mb-1 font-medium">Deleted</div>
            <ul className="list-disc space-y-0.5 pl-4 text-ink-muted">
              <li>Cards, runs, gates and idea chats</li>
              <li>The factory&apos;s clone and worktrees</li>
              <li>Setup drafts and the git mirror</li>
            </ul>
          </div>
          <div>
            <div className="mb-1 font-medium">Kept</div>
            <ul className="list-disc space-y-0.5 pl-4 text-ink-muted">
              <li>Your repo and checkout</li>
              <li>Branches already pushed</li>
              <li>Anything committed to .factory/</li>
            </ul>
          </div>
        </div>
        <label className="flex flex-col gap-1.5">
          <span className="text-xs font-medium text-ink-muted">
            Type <span className="font-mono text-ink">{project.name}</span> to confirm
          </span>
          <input className="font-mono" value={typed} autoFocus onChange={(e) => setTyped(e.target.value)} onKeyDown={(e) => e.key === "Enter" && matches && !remove.isPending && remove.mutate(false)} />
        </label>
        {remove.error && (
          <Callout tone={busy ? "warn" : "err"}>
            {remove.error.message}
            {busy && " Removing it now cancels those runs."}
          </Callout>
        )}
        <div className="flex justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="danger" disabled={!matches || remove.isPending} onClick={() => remove.mutate(busy)}>
            {remove.isPending ? "Removing…" : busy ? "Cancel runs and remove" : "Remove project"}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

/** The onboarding object is untyped in openapi.yaml; show its fields readably. */
function Onboarding({ data }: { data: Record<string, unknown> }) {
  return <Facts items={Object.entries(data).map(([k, v]) => [humanize(k), <Value v={v} />])} />;
}

function Value({ v }: { v: unknown }) {
  if (v === null || v === undefined || v === "") return <span className="text-ink-faint">–</span>;
  if (typeof v === "string" || typeof v === "number" || typeof v === "boolean") return <span className="font-mono text-xs">{String(v)}</span>;
  if (Array.isArray(v)) {
    if (!v.length) return <span className="text-ink-faint">none</span>;
    if (v.every((x) => typeof x !== "object" || x === null)) return <span className="font-mono text-xs">{v.join(", ")}</span>;
    return (
      <ul className="flex flex-col gap-2">
        {v.map((x, i) => (
          <li key={i}>
            <Value v={x} />
          </li>
        ))}
      </ul>
    );
  }
  return <Onboarding data={v as Record<string, unknown>} />;
}
