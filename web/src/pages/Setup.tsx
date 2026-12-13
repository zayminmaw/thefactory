import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "../api/client";
import { qk, useDecideGate, useSetup } from "../api/queries";
import type { Project, Setup } from "../api/types";
import { ErrorNote, Loading } from "../components/Evidence";
import { useToast } from "../components/Toast";
import { useProjectId } from "../hooks";
import { dateTime } from "../lib/format";

export function SetupPage() {
  const pid = useProjectId()!;
  const setup = useSetup(pid);
  if (setup.isPending) return <Loading what="setup" />;
  if (setup.error) return <ErrorNote error={setup.error} />;
  return <SetupView key={pid} pid={pid} setup={setup.data} />;
}

function SetupView({ pid, setup }: { pid: number; setup: Setup }) {
  const qc = useQueryClient();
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
  const patch = useMutation({
    mutationFn: (body: { hooks_confirmed?: boolean; default_branch?: string }) =>
      unwrap(api.PATCH("/api/projects/{id}", { params: { path: { id: pid } }, body })),
    onSuccess: (proj) => {
      qc.setQueryData<Project[]>(qk.projects, (l) => l?.map((x) => (x.id === proj.id ? proj : x)));
      qc.invalidateQueries({ queryKey: qk.setup(pid) });
    },
  });
  const decide = useDecideGate({
    onSuccess: (_g, { approve }) => {
      toast(approve ? "Setup approved; the setup branch will be pushed" : "Setup rejected", "ok");
      qc.invalidateQueries({ queryKey: qk.setup(pid) });
    },
  });

  return (
    <div className="setup page">
      <header className="row">
        <h2>Project setup: {p.name}</h2>
        <span className={`badge status-${p.status}`}>{p.status}</span>
        <span className="grow" />
        <button className="small" onClick={() => onboard.mutate()} disabled={onboard.isPending}>
          Re-run onboarding scan
        </button>
        <button className="small" onClick={() => librarian.mutate()} disabled={librarian.isPending} title="Ask the Librarian to propose memory updates">
          Run Librarian
        </button>
      </header>
      <dl className="facts">
        <dt>Repo</dt>
        <dd className="mono">{p.repo_url || p.source_path}</dd>
        <dt>Default branch</dt>
        <dd className="mono">{p.default_branch}</dd>
        <dt>Clone</dt>
        <dd className="mono">{p.clone_path}</dd>
        <dt>Greenfield</dt>
        <dd>{p.settings.greenfield ? "yes" : "no"}</dd>
      </dl>

      {setup.gate_id != null && (
        <section className="callout">
          <b>The setup files are waiting for your approval.</b> Approving pushes the <span className="mono">factory/setup</span> branch
          (high tier, because it touches <span className="mono">.factory/</span>). Save any edits first.
          <div className="row">
            <button className="primary" onClick={() => decide.mutate({ id: setup.gate_id!, approve: true })} disabled={decide.isPending || dirty}>
              Approve setup
            </button>
            <button className="danger" onClick={() => decide.mutate({ id: setup.gate_id!, approve: false })} disabled={decide.isPending}>
              Reject
            </button>
          </div>
        </section>
      )}

      <section>
        <h3>Onboarding scan</h3>
        {setup.onboarding ? <Onboarding data={setup.onboarding} /> : <p className="muted">No scan results yet.</p>}
      </section>

      <section>
        <h3>Hooks and MCP servers found</h3>
        {setup.hooks_found?.length ? (
          <>
            <p className="warning">
              These run without a prompt whenever an agent starts in this repo. Confirm only if you trust them.
            </p>
            <ul className="mono small">
              {setup.hooks_found.map((h) => (
                <li key={h}>{h}</li>
              ))}
            </ul>
            <label className="check">
              <input
                type="checkbox"
                checked={p.settings.hooks_confirmed}
                disabled={patch.isPending}
                onChange={(e) => patch.mutate({ hooks_confirmed: e.target.checked })}
              />
              I trust these hooks; let agents run with them
            </label>
          </>
        ) : (
          <p className="muted">None found.</p>
        )}
      </section>

      <section>
        <h3>Setup files</h3>
        {paths.length === 0 && <p className="muted">No drafts yet; the onboarding scan writes them.</p>}
        {paths.map((path) => (
          <label key={path} className="field">
            <span className="mono">
              .factory/{path}
              {files[path] !== setup.files[path] && <span className="muted"> (edited)</span>}
            </span>
            <textarea
              className="mono"
              rows={Math.min(30, Math.max(6, (files[path] ?? "").split("\n").length + 1))}
              value={files[path] ?? ""}
              onChange={(e) => setFiles({ ...files, [path]: e.target.value })}
              spellCheck={false}
            />
          </label>
        ))}
        {paths.length > 0 && (
          <div className="row">
            <button className="primary" disabled={!dirty || save.isPending} onClick={() => save.mutate()}>
              Save
            </button>
            {dirty && (
              <button className="ghost" onClick={() => setFiles({ ...setup.files })}>
                Discard edits
              </button>
            )}
          </div>
        )}
      </section>

      <section>
        <h3>Baseline CI</h3>
        <p>
          Result:{" "}
          <b className={setup.baseline_green ? "ok-text" : "error-text"}>{setup.baseline_green ? "green" : "not green"}</b>
          {p.settings.baseline_at ? <span className="muted"> · {dateTime(p.settings.baseline_at)}</span> : null}
        </p>
        {!setup.baseline_green && (
          <p className="muted small">
            While the baseline is red, a “Fix baseline” card sits at the top of Ready and nothing else is dispatched.
          </p>
        )}
        <button onClick={() => baseline.mutate()} disabled={baseline.isPending}>
          Run baseline again
        </button>
        {setup.baseline_log && (
          <details open={!setup.baseline_green}>
            <summary>Log</summary>
            <pre className="log">{setup.baseline_log}</pre>
          </details>
        )}
      </section>
    </div>
  );
}

/** The onboarding object is untyped in openapi.yaml; show its fields readably. */
function Onboarding({ data }: { data: Record<string, unknown> }) {
  return (
    <dl className="facts">
      {Object.entries(data).map(([k, v]) => (
        <div key={k}>
          <dt>{k.replace(/_/g, " ")}</dt>
          <dd>
            <Value v={v} />
          </dd>
        </div>
      ))}
    </dl>
  );
}

function Value({ v }: { v: unknown }) {
  if (v === null || v === undefined || v === "") return <span className="muted">–</span>;
  if (typeof v === "string" || typeof v === "number" || typeof v === "boolean") return <span className="mono">{String(v)}</span>;
  if (Array.isArray(v)) {
    if (!v.length) return <span className="muted">none</span>;
    if (v.every((x) => typeof x !== "object" || x === null)) return <span className="mono">{v.join(", ")}</span>;
    return (
      <ul>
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
