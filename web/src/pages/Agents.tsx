import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "../api/client";
import { qk, useBackends, useSettings } from "../api/queries";
import type { Backend, Settings, SettingsPatch } from "../api/types";
import { BACKEND_STATE_LABEL, BACKEND_TONE, BackendDot } from "../components/Badges";
import { IconCheck, IconCopy, IconPlus, IconRefresh, IconTerminal, IconX } from "../components/icons";
import { SignInTerminal, type TerminalCmd } from "../components/Terminal";
import { useToast } from "../components/Toast";
import { Badge, Button, Callout, cx, ErrorNote, Facts, Field, IconButton, Loading, Page, PageHeader, Panel, Switch, Tabs } from "../components/ui";
import { useTabParam } from "../hooks";
import { describeError } from "../lib/errors";
import { dateTime, timeAgo } from "../lib/format";
import { GitHubTokenPanel } from "../components/GitHub";

const DEFAULT_ACCOUNT = "default";
const ACCOUNT_NAME = /^[a-z0-9][a-z0-9-]{0,31}$/;

const SETTINGS_TABS = [
  { id: "agents", label: "Agents" },
  { id: "models", label: "Models" },
  { id: "limits", label: "Limits" },
  { id: "github", label: "GitHub" },
  { id: "server", label: "Server" },
] as const;
type SettingsTab = (typeof SETTINGS_TABS)[number]["id"];
const SETTINGS_TAB_IDS = SETTINGS_TABS.map((t) => t.id);

export function Agents() {
  const [tab, setTab] = useTabParam<SettingsTab>(SETTINGS_TAB_IDS);

  return (
    <Page>
      <PageHeader
        title="Agents and settings"
        description="The CLIs that do the work, and the factory-wide settings they run with. Sign-in happens in each vendor's own flow; thefactory never sees your credentials."
      />
      <Tabs tabs={SETTINGS_TABS} value={tab} onChange={setTab} className="-mt-2" />
      {tab === "agents" && <AgentsTab />}
      {tab === "github" && <GitHubTokenPanel />}
      {/* Always mounted, so unsaved model and limit edits survive switching tabs. */}
      <SettingsSection tab={tab} onTab={setTab} />
    </Page>
  );
}

function AgentsTab() {
  const backends = useBackends();
  const qc = useQueryClient();
  const [term, setTerm] = useState<TerminalCmd | null>(null);
  return (
    <>
      <section className="grid grid-cols-1 gap-4 md:grid-cols-2">
        {backends.isPending ? (
          <Loading />
        ) : backends.error ? (
          <ErrorNote error={backends.error} />
        ) : (
          backends.data.map((b) => <BackendCard key={b.name} b={b} term={term} onTerm={setTerm} />)
        )}
      </section>
      {backends.data && backends.data.length > 0 && backends.data.every((b) => !b.enabled) && (
        <Callout tone="warn">Every agent is turned off. Cards wait in their column until you turn one back on.</Callout>
      )}
      {term && (
        <Panel
          title={
            <span className="flex items-center gap-2">
              <IconTerminal /> Sign-in terminal
            </span>
          }
          description="Runs the same sign-in command in the container. Finish sign-in in your browser; credentials stay in the account's own folder."
          actions={
            <IconButton label="Close terminal" onClick={() => setTerm(null)}>
              <IconX />
            </IconButton>
          }
          bodyClassName="p-0"
        >
          <SignInTerminal key={term} cmd={term} onExit={() => qc.invalidateQueries({ queryKey: qk.backends })} />
        </Panel>
      )}
    </>
  );
}

function BackendCard({ b, term, onTerm }: { b: Backend; term: TerminalCmd | null; onTerm: (c: TerminalCmd | null) => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const toggle = useMutation({
    // The PATCH replaces the whole list, so toggles on different cards run one
    // at a time, each building on the settings the previous one saved.
    scope: { id: "disabled-backends" },
    mutationFn: async (enabled: boolean) => {
      const s = await qc.ensureQueryData({ queryKey: qk.settings, queryFn: () => unwrap(api.GET("/api/settings")) });
      const off = s.disabled_backends.filter((n) => n !== b.name);
      const next = enabled ? off : [...off, b.name];
      return unwrap(api.PATCH("/api/settings", { body: { disabled_backends: next } }));
    },
    onSuccess: (s, enabled) => {
      qc.setQueryData(qk.settings, s);
      qc.invalidateQueries({ queryKey: qk.backends });
      toast(enabled ? `${b.name} turned on` : `${b.name} turned off; its roles use the other agent`, "ok");
    },
  });
  const check = useMutation({
    mutationFn: () => unwrap(api.POST("/api/backends/{name}/check", { params: { path: { name: b.name } } })),
    onSuccess: (r) => {
      toast(r.ok ? `${b.name}: check passed` : describeError(r.error, b.name), r.ok ? "ok" : "error");
      qc.invalidateQueries({ queryKey: qk.backends });
    },
  });
  const usage = b.limit ? Math.min(1, b.running / b.limit) : 0;
  const termOpen = !!b.sign_in && term === b.sign_in.key;
  return (
    <div className={cx("flex flex-col gap-4 rounded-xl border border-line bg-surface p-5 shadow-card transition-opacity", !b.enabled && "opacity-70")}>
      <div className="flex items-start gap-3">
        <div className="flex-1">
          <div className="flex items-center gap-2">
            <h3 className="text-base font-semibold">{b.name}</h3>
            <Badge tone={BACKEND_TONE[b.state] ?? "neutral"}>
              <BackendDot state={b.state} className="size-1.5" />
              {BACKEND_STATE_LABEL[b.state]}
            </Badge>
          </div>
          <div className="mt-0.5 font-mono text-xs text-ink-faint">{b.version || "version unknown"}</div>
        </div>
        <div className="flex items-center gap-3">
          <Button size="xs" variant="ghost" onClick={() => check.mutate()} disabled={check.isPending} title="Run a tiny prompt to confirm sign-in">
            <IconRefresh size={13} /> {check.isPending ? "Checking…" : "Check"}
          </Button>
          <Switch
            checked={b.enabled}
            onChange={(v) => !toggle.isPending && toggle.mutate(v)}
            label={b.enabled ? "On" : "Off"}
            title={b.enabled ? `Turn ${b.name} off: no new runs start on it, and its roles move to the other agent` : `Turn ${b.name} back on`}
          />
        </div>
      </div>
      <div className="flex items-center gap-3 text-xs">
        <span className="text-ink-muted">Running</span>
        <div className="h-1.5 flex-1 rounded-full bg-accent-soft">
          <div className="h-1.5 rounded-full bg-accent transition-[width]" style={{ width: `${usage * 100}%` }} />
        </div>
        <span className="font-medium tabular-nums">
          {b.running} of {b.limit}
        </span>
      </div>
      <div className="flex flex-col gap-1 text-[13px]">
        <p className="break-words text-ink">{b.detail || "No detail"}</p>
        <p className="text-xs text-ink-faint">{b.checked_at ? `Last checked ${timeAgo(b.checked_at)}` : "Never checked"}</p>
        {b.rate_limited_until ? <p className="text-xs font-medium text-warn">Usage limited until {dateTime(b.rate_limited_until)}</p> : null}
      </div>
      <AccountPicker b={b} onSwitch={() => termOpen && onTerm(null)} />
      {b.sign_in && (
        <div className="flex flex-col gap-2 border-t border-line pt-4">
          <div className="text-xs text-ink-muted">
            Sign in to <span className="font-medium text-ink">{b.account}</span> by running this in your own terminal, then press Check:
          </div>
          <CopyCommand command={b.sign_in.command} />
          <div>
            <Button size="xs" variant={termOpen ? "primary" : "ghost"} title="Run the same command in a terminal on this page" onClick={() => onTerm(termOpen ? null : b.sign_in!.key)}>
              <IconTerminal size={13} /> {termOpen ? "Close terminal" : "Or open a terminal here"}
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}

function CopyCommand({ command }: { command: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="flex items-start gap-2 rounded-lg border border-line bg-[#0c0c0e] px-3 py-2">
      <code className="flex-1 font-mono text-xs leading-5 break-all text-zinc-200 select-all">{command}</code>
      <IconButton
        label={copied ? "Copied" : "Copy command"}
        onClick={() =>
          navigator.clipboard?.writeText(command).then(() => {
            setCopied(true);
            setTimeout(() => setCopied(false), 1500);
          })
        }
      >
        {copied ? <IconCheck size={14} /> : <IconCopy size={14} />}
      </IconButton>
    </div>
  );
}

// AccountPicker switches which sign-in the backend runs with. Each named
// account is its own CLI config folder; default is the CLI's own.
function AccountPicker({ b, onSwitch }: { b: Backend; onSwitch: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const settings = useSettings();
  const [adding, setAdding] = useState(false);
  const [name, setName] = useState("");
  const acc = settings.data?.accounts?.[b.name] ?? { names: [], active: DEFAULT_ACCOUNT };
  const save = useMutation({
    // The PATCH replaces this backend's list, so changes run one at a time.
    scope: { id: "accounts" },
    mutationFn: async (next: { names: string[]; active: string }) =>
      unwrap(api.PATCH("/api/settings", { body: { accounts: { [b.name]: next } } })),
    onSuccess: (s, next) => {
      qc.setQueryData(qk.settings, s);
      qc.invalidateQueries({ queryKey: qk.backends });
      if (next.active !== acc.active) {
        onSwitch();
        toast(`${b.name} now uses the ${next.active} account`, "ok");
      }
      setAdding(false);
      setName("");
    },
  });
  const valid = ACCOUNT_NAME.test(name) && name !== DEFAULT_ACCOUNT && !acc.names.includes(name);
  const add = () => valid && save.mutate({ names: [...acc.names, name], active: name });
  const remove = () =>
    acc.active !== DEFAULT_ACCOUNT &&
    confirm(`Stop using the ${acc.active} account? Its sign-in folder stays in the agent's home; add the name again to use it.`) &&
    save.mutate({ names: acc.names.filter((n) => n !== acc.active), active: DEFAULT_ACCOUNT });

  return (
    <div className="flex flex-wrap items-center gap-2 border-t border-line pt-4 text-[13px]">
      <span className="text-xs text-ink-muted">Account</span>
      {adding ? (
        <>
          <input
            className="h-7 w-40 py-0 font-mono text-[13px]"
            aria-label={`New ${b.name} account name`}
            placeholder="e.g. work"
            value={name}
            autoFocus
            onChange={(e) => setName(e.target.value.toLowerCase())}
            onKeyDown={(e) => e.key === "Enter" && add()}
          />
          <Button variant="primary" disabled={!valid || save.isPending} onClick={add}>
            Add
          </Button>
          <Button variant="ghost" onClick={() => setAdding(false)}>
            Cancel
          </Button>
          {name && !valid && <span className="w-full text-xs text-err">Use lowercase letters, digits and dashes; a new name other than default.</span>}
        </>
      ) : (
        <>
          <select
            className="h-7 w-auto min-w-32 py-0 text-[13px]"
            aria-label={`${b.name} account`}
            value={acc.active}
            disabled={save.isPending || settings.isPending}
            onChange={(e) => save.mutate({ names: acc.names, active: e.target.value })}
          >
            <option value={DEFAULT_ACCOUNT}>default</option>
            {acc.names.map((n) => (
              <option key={n} value={n}>
                {n}
              </option>
            ))}
          </select>
          <Button variant="ghost" title="Add another sign-in for this CLI, e.g. a work account" onClick={() => setAdding(true)}>
            <IconPlus size={13} /> Add account
          </Button>
          {acc.active !== DEFAULT_ACCOUNT && (
            <Button variant="danger-ghost" disabled={save.isPending} onClick={remove}>
              Remove
            </Button>
          )}
        </>
      )}
    </div>
  );
}

// Which roles use each tier in the default factory.yaml.
const TIER_HINT: Record<string, string> = {
  small: "Spec Checker, Release",
  mid: "Implementer, Fixer, Test Author",
  strong: "Planner, Reviewer, Librarian, Ticket Writer",
};

type Grid = Record<string, Record<string, string>>;

function SettingsSection({ tab, onTab }: { tab: SettingsTab; onTab: (t: SettingsTab) => void }) {
  const settings = useSettings();
  // The Agents and GitHub tabs have their own loading states.
  const mine = tab !== "agents" && tab !== "github";
  if (settings.isPending) return mine ? <Loading what="settings" /> : null;
  if (settings.error) return mine ? <ErrorNote error={settings.error} /> : null;
  // The agent switches and account pickers also save settings; keep them from resetting unsaved edits here.
  return (
    <SettingsForm key={JSON.stringify({ ...settings.data, disabled_backends: undefined, accounts: undefined })} s={settings.data} tab={tab} onTab={onTab} />
  );
}

function SettingsForm({ s, tab, onTab }: { s: Settings; tab: SettingsTab; onTab: (t: SettingsTab) => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [perBackend, setPerBackend] = useState(s.concurrency.per_backend);
  const [build, setBuild] = useState(s.concurrency.build);
  const [stall, setStall] = useState(s.stall_minutes);
  const [models, setModels] = useState<Grid>(() => structuredClone(s.models));
  const [efforts, setEfforts] = useState<Grid>(() => structuredClone(s.efforts));
  const backends = [...new Set([...Object.keys(s.models), ...Object.keys(s.effort_levels)])].sort();

  const save = useMutation({
    mutationFn: (body: SettingsPatch) => unwrap(api.PATCH("/api/settings", { body })),
    onSuccess: (next) => {
      qc.setQueryData(qk.settings, next);
      toast("Settings saved", "ok");
    },
  });

  const clean = (g: Grid) => Object.fromEntries(backends.map((b) => [b, Object.fromEntries(Object.entries(g[b] ?? {}).filter(([, v]) => v))]));
  const body: SettingsPatch = {};
  if (perBackend !== s.concurrency.per_backend || build !== s.concurrency.build) body.concurrency = { per_backend: perBackend, build };
  if (stall !== s.stall_minutes) body.stall_minutes = stall;
  if (JSON.stringify(clean(models)) !== JSON.stringify(clean(s.models))) body.models = clean(models);
  if (JSON.stringify(clean(efforts)) !== JSON.stringify(clean(s.efforts))) body.efforts = clean(efforts);
  const dirty = Object.keys(body).length > 0;
  const modelsDirty = !!(body.models || body.efforts);
  const limitsDirty = !!(body.concurrency || body.stall_minutes !== undefined);
  const dirtyTabs = SETTINGS_TABS.filter((t) => (t.id === "models" && modelsDirty) || (t.id === "limits" && limitsDirty));
  const clamp = (n: number) => Math.max(1, Math.min(8, Math.round(n) || 1));
  const setCell = (set: (f: (g: Grid) => Grid) => void, b: string, t: string, v: string) => set((g) => ({ ...g, [b]: { ...g[b], [t]: v } }));

  return (
    <>
      {tab === "models" && (
        <Panel
          title="Models and effort"
          description="Roles name a tier, not a model. Pick each tier's model and reasoning effort per backend; blank uses the CLI's default. A role can override effort in factory.yaml (roles.<role>.effort)."
          bodyClassName="p-0"
        >
          <div className="overflow-x-auto">
            <table className="w-full text-[13px]">
              <thead className="text-left text-xs text-ink-muted">
                <tr className="border-b border-line">
                  <th className="w-60 px-4 py-2.5 font-medium">Tier</th>
                  {backends.map((b) => (
                    <th key={b} className="px-4 py-2.5 font-medium">
                      {b}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {s.tiers.map((t) => (
                  <tr key={t}>
                    <td className="px-4 py-3 align-top">
                      <div className="font-medium capitalize">{t}</div>
                      <div className="text-xs text-ink-faint">{TIER_HINT[t]}</div>
                    </td>
                    {backends.map((b) => (
                      <td key={b} className="px-4 py-3">
                        <div className="grid grid-cols-[1fr_8.5rem] gap-2">
                          <input
                            className="h-8 py-0 font-mono text-[13px]"
                            aria-label={`${b} ${t} model`}
                            placeholder="CLI default"
                            value={models[b]?.[t] ?? ""}
                            onChange={(e) => setCell(setModels, b, t, e.target.value)}
                          />
                          <select
                            className="h-8 py-0 text-[13px]"
                            aria-label={`${b} ${t} effort`}
                            value={efforts[b]?.[t] ?? ""}
                            onChange={(e) => setCell(setEfforts, b, t, e.target.value)}
                          >
                            <option value="">Default effort</option>
                            {(s.effort_levels[b] ?? []).map((l) => (
                              <option key={l} value={l}>
                                {l}
                              </option>
                            ))}
                          </select>
                        </div>
                      </td>
                    ))}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}

      {tab === "limits" && (
        <Panel title="Concurrency" description="Limits apply across all projects on this factory.">
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
            <Field label="Runs per backend" hint="1–8 agent runs at once on each CLI">
              <input type="number" min={1} max={8} value={perBackend} onChange={(e) => setPerBackend(clamp(Number(e.target.value)))} />
            </Field>
            <Field label="Build slots" hint="1–8 CI and preview jobs at once">
              <input type="number" min={1} max={8} value={build} onChange={(e) => setBuild(clamp(Number(e.target.value)))} />
            </Field>
            <Field label="Stall after (minutes)" hint="A run with no output this long is stopped">
              <input type="number" min={1} value={stall} onChange={(e) => setStall(Math.max(1, Number(e.target.value) || 1))} />
            </Field>
          </div>
        </Panel>
      )}

      {dirty && (
        <div className="sticky bottom-0 z-10 flex items-center justify-end gap-3 rounded-xl border border-accent-line bg-surface/95 px-4 py-3 shadow-card backdrop-blur">
          <span className="mr-auto text-xs text-ink-muted">
            Unsaved changes in{" "}
            {dirtyTabs.map((t, i) => (
              <span key={t.id}>
                {i > 0 && " and "}
                <button type="button" className="cursor-pointer font-medium text-accent hover:underline" onClick={() => onTab(t.id)}>
                  {t.label}
                </button>
              </span>
            ))}
            .
          </span>
          <Button
            variant="ghost"
            onClick={() => {
              setPerBackend(s.concurrency.per_backend);
              setBuild(s.concurrency.build);
              setStall(s.stall_minutes);
              setModels(structuredClone(s.models));
              setEfforts(structuredClone(s.efforts));
            }}
          >
            Discard
          </Button>
          <Button variant="primary" disabled={save.isPending} onClick={() => save.mutate(body)}>
            {save.isPending ? "Saving…" : "Save settings"}
          </Button>
        </div>
      )}

      {tab === "server" && (
        <Panel title="Server" description="Read from /data/settings.yaml. Edit the file and restart to change these.">
          <Facts
            items={[
              ["Port", String(s.port)],
              ["Preview ports", `${s.preview_ports.from}–${s.preview_ports.to}`],
              [
                "Retention",
                <ul className="flex flex-col gap-0.5">
                  <li>Runs: {s.retention.runs_days} days</li>
                  <li>Events: {s.retention.events_days} days</li>
                  <li>Failure signatures: {s.retention.signatures_days} days</li>
                  <li>Worktrees: {s.retention.worktree_hours} hours</li>
                </ul>,
              ],
              ["Docker socket", s.docker_socket ? "enabled (grants host-level Docker control)" : "off"],
              ["Network", s.exposed ? "exposed beyond this machine" : "127.0.0.1 only"],
            ]}
          />
          {s.docker_socket && (
            <Callout tone="warn" className="mt-4">
              The Docker socket is mounted. Agents can control the host&apos;s Docker.
            </Callout>
          )}
        </Panel>
      )}
    </>
  );
}
