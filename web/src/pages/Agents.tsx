import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "../api/client";
import { qk, useBackends, useSettings } from "../api/queries";
import type { Settings, SettingsPatch } from "../api/types";
import { BACKEND_STATE_LABEL, StatusDot } from "../components/Badges";
import { ErrorNote, Loading } from "../components/Evidence";
import { SignInTerminal, type TerminalCmd } from "../components/Terminal";
import { useToast } from "../components/Toast";
import { dateTime, timeAgo } from "../lib/format";

const SIGN_IN: { cmd: TerminalCmd; label: string; detail: string }[] = [
  { cmd: "claude-login", label: "Claude: sign in", detail: "Runs claude, then /login" },
  { cmd: "claude-setup-token", label: "Claude: setup token", detail: "Runs claude setup-token" },
  { cmd: "codex-login", label: "Codex: sign in", detail: "Runs codex login --device-auth" },
];

export function Agents() {
  const backends = useBackends();
  const qc = useQueryClient();
  const toast = useToast();
  const [term, setTerm] = useState<TerminalCmd | null>(null);
  const check = useMutation({
    mutationFn: (name: string) => unwrap(api.POST("/api/backends/{name}/check", { params: { path: { name } } })),
    onSuccess: (r, name) => {
      toast(r.ok ? `${name}: check passed` : `${name}: ${r.error}`, r.ok ? "ok" : "error");
      qc.invalidateQueries({ queryKey: qk.backends });
    },
  });

  return (
    <div className="agents page">
      <h2>Agents</h2>
      <p className="note">Sign-in happens in the vendor&apos;s own flow; thefactory never sees your credentials.</p>
      <section>
        <h3>Backends</h3>
        {backends.isPending ? (
          <Loading />
        ) : backends.error ? (
          <ErrorNote error={backends.error} />
        ) : (
          <table className="table">
            <thead>
              <tr>
                <th>Backend</th>
                <th>State</th>
                <th>Version</th>
                <th>Running</th>
                <th>Detail</th>
                <th>Checked</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {backends.data.map((b) => (
                <tr key={b.name}>
                  <td>
                    <b>{b.name}</b>
                  </td>
                  <td>
                    <StatusDot state={b.state} /> {BACKEND_STATE_LABEL[b.state]}
                    {b.rate_limited_until ? <div className="muted small">until {dateTime(b.rate_limited_until)}</div> : null}
                  </td>
                  <td className="mono">{b.version || "–"}</td>
                  <td>
                    {b.running}/{b.limit}
                  </td>
                  <td className="small">{b.detail}</td>
                  <td className="muted small">{b.checked_at ? timeAgo(b.checked_at) : "never"}</td>
                  <td>
                    <button className="small" onClick={() => check.mutate(b.name)} disabled={check.isPending && check.variables === b.name}>
                      {check.isPending && check.variables === b.name ? "Checking…" : "Run check"}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>

      <section>
        <h3>Sign in</h3>
        <p className="muted small">
          Opens a terminal in the container running the vendor&apos;s own command. Finish sign-in in your browser; credentials stay
          in the CLI&apos;s own folder. An API key in <span className="mono">.env</span> works instead.
        </p>
        <div className="row wrap">
          {SIGN_IN.map((s) => (
            <button key={s.cmd} title={s.detail} className={term === s.cmd ? "primary" : ""} onClick={() => setTerm(s.cmd)}>
              {s.label}
            </button>
          ))}
          {term && (
            <button className="ghost" onClick={() => setTerm(null)}>
              Close terminal
            </button>
          )}
        </div>
        {term && <SignInTerminal key={term} cmd={term} onExit={() => qc.invalidateQueries({ queryKey: qk.backends })} />}
      </section>

      <SettingsSection />
    </div>
  );
}

const TIERS = ["low", "medium", "high"];

function SettingsSection() {
  const settings = useSettings();
  if (settings.isPending) return <Loading what="settings" />;
  if (settings.error) return <ErrorNote error={settings.error} />;
  return <SettingsForm key={JSON.stringify(settings.data)} s={settings.data} />;
}

function SettingsForm({ s }: { s: Settings }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [perBackend, setPerBackend] = useState(s.concurrency.per_backend);
  const [build, setBuild] = useState(s.concurrency.build);
  const [stall, setStall] = useState(s.stall_minutes);
  const [models, setModels] = useState<Record<string, Record<string, string>>>(() => structuredClone(s.models ?? {}));
  const backends = Object.keys(models).sort();
  // openapi.yaml types models as a map of maps; the server keys it backend -> tier -> model.
  const tiers = [...new Set([...TIERS, ...backends.flatMap((b) => Object.keys(models[b] ?? {}))])];

  const save = useMutation({
    mutationFn: (body: SettingsPatch) => unwrap(api.PATCH("/api/settings", { body })),
    onSuccess: (next) => {
      qc.setQueryData(qk.settings, next);
      toast("Settings saved", "ok");
    },
  });

  const body: SettingsPatch = {};
  if (perBackend !== s.concurrency.per_backend || build !== s.concurrency.build) body.concurrency = { per_backend: perBackend, build };
  if (stall !== s.stall_minutes) body.stall_minutes = stall;
  if (JSON.stringify(models) !== JSON.stringify(s.models ?? {})) body.models = models;
  const dirty = Object.keys(body).length > 0;
  const clamp = (n: number) => Math.max(1, Math.min(8, Math.round(n) || 1));

  return (
    <section>
      <h3>Settings</h3>
      <div className="grid3">
        <label className="field">
          <span>Runs per backend (1–8)</span>
          <input type="number" min={1} max={8} value={perBackend} onChange={(e) => setPerBackend(clamp(Number(e.target.value)))} />
        </label>
        <label className="field">
          <span>Build slots (1–8)</span>
          <input type="number" min={1} max={8} value={build} onChange={(e) => setBuild(clamp(Number(e.target.value)))} />
        </label>
        <label className="field">
          <span>Stall after (minutes)</span>
          <input type="number" min={1} value={stall} onChange={(e) => setStall(Math.max(1, Number(e.target.value) || 1))} />
        </label>
      </div>
      <h4>Model per tier</h4>
      <table className="table">
        <thead>
          <tr>
            <th>Backend</th>
            {tiers.map((t) => (
              <th key={t}>{t}</th>
            ))}
          </tr>
        </thead>
        <tbody>
          {backends.map((b) => (
            <tr key={b}>
              <td>
                <b>{b}</b>
              </td>
              {tiers.map((t) => (
                <td key={t}>
                  <input
                    className="mono"
                    aria-label={`${b} ${t} model`}
                    value={models[b]?.[t] ?? ""}
                    onChange={(e) => setModels({ ...models, [b]: { ...models[b], [t]: e.target.value } })}
                  />
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
      <div className="row">
        <button className="primary" disabled={!dirty || save.isPending} onClick={() => save.mutate(body)}>
          Save settings
        </button>
      </div>
      <dl className="facts muted">
        <dt>Port</dt>
        <dd>{s.port}</dd>
        <dt>Preview ports</dt>
        <dd>
          {s.preview_ports.from}–{s.preview_ports.to}
        </dd>
        <dt>Retention</dt>
        <dd>
          runs {s.retention.runs_days}d · events {s.retention.events_days}d · signatures {s.retention.signatures_days}d · worktrees{" "}
          {s.retention.worktree_hours}h
        </dd>
        <dt>Docker socket</dt>
        <dd>{s.docker_socket ? "enabled (grants host-level Docker control)" : "off"}</dd>
        <dt>Exposed on network</dt>
        <dd>{s.exposed ? "yes" : "no (127.0.0.1 only)"}</dd>
      </dl>
    </section>
  );
}
