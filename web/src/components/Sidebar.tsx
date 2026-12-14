import { useState, type ReactNode } from "react";
import { NavLink, useNavigate } from "react-router";
import { useBackends, useGates, useProjects } from "../api/queries";
import type { Project } from "../api/types";
import type { StreamStatus } from "../live/stream";
import { notificationsEnabled, setNotifications } from "../live/notify";
import { dateTime } from "../lib/format";
import { BACKEND_STATE_LABEL, BackendDot, StatusDot } from "./Badges";
import {
  IconBoard,
  IconCheck,
  IconChevronDown,
  IconCpu,
  IconChart,
  IconFactory,
  IconInbox,
  IconPlay,
  IconPlus,
  IconSettings,
  IconSpark,
} from "./icons";
import { NewProjectDialog } from "./NewProjectDialog";
import { cx, Menu, MenuItem, Switch, type Tone } from "./ui";

const PROJECT_TONE: Record<string, Tone> = { ready: "ok", new: "warn", cloning: "warn", onboarding: "accent", error: "err" };

export function Sidebar({ pid, stream }: { pid?: number; stream: StreamStatus }) {
  const projects = useProjects();
  const navigate = useNavigate();
  const [creating, setCreating] = useState(false);
  const gates = useGates(pid);
  const project = projects.data?.find((p) => p.id === pid);
  const base = pid ? `/p/${pid}` : "";
  const needs = gates.data?.length ?? 0;

  return (
    <aside className="flex h-full w-60 shrink-0 flex-col border-r border-line bg-surface">
      <div className="flex h-14 items-center gap-2 px-4">
        <span className="flex size-7 items-center justify-center rounded-lg bg-accent text-accent-ink shadow-card">
          <IconFactory size={15} />
        </span>
        <NavLink to="/" className="text-[15px] font-semibold tracking-tight text-ink">
          thefactory
        </NavLink>
      </div>

      <div className="px-3 pb-2">
        <ProjectSwitcher
          projects={projects.data ?? []}
          current={project}
          loading={projects.isPending}
          onPick={(p) => navigate(`/p/${p.id}`)}
          onNew={() => setCreating(true)}
        />
      </div>

      <nav className="flex flex-1 flex-col gap-0.5 overflow-y-auto px-3 py-2 scrollbar-thin">
        {pid ? (
          <>
            <NavItem to={base} end icon={<IconBoard />}>
              Board
            </NavItem>
            <NavItem to={`${base}/inbox`} icon={<IconInbox />} badge={needs > 0 ? <NeedsCount n={needs} /> : null}>
              Needs you
            </NavItem>
            <NavItem to={`${base}/ideas`} icon={<IconSpark />}>
              Ideas
            </NavItem>
            <NavItem to={`${base}/run`} icon={<IconPlay />}>
              Run
            </NavItem>
            <NavItem to={`${base}/metrics`} icon={<IconChart />}>
              Metrics
            </NavItem>
            <NavItem to={`${base}/setup`} icon={<IconSettings />}>
              Project setup
            </NavItem>
          </>
        ) : (
          <p className="px-2.5 py-2 text-xs text-ink-faint">Pick or create a project to see its board.</p>
        )}
        <div className="mt-4 mb-1 px-2.5 text-[11px] font-semibold tracking-wide text-ink-faint uppercase">Factory</div>
        <NavItem to="/agents" icon={<IconCpu />}>
          Agents and settings
        </NavItem>
      </nav>

      <SidebarFooter stream={stream} />

      {creating && (
        <NewProjectDialog
          onClose={() => setCreating(false)}
          onCreated={(p) => {
            setCreating(false);
            navigate(`/p/${p.id}/${p.settings?.greenfield ? "ideas" : "setup"}`);
          }}
        />
      )}
    </aside>
  );
}

function NeedsCount({ n }: { n: number }) {
  return <span className="ml-auto rounded-full bg-err px-1.5 text-[11px] leading-[18px] font-semibold text-white tabular-nums">{n}</span>;
}

function NavItem({ to, end, icon, badge, children }: { to: string; end?: boolean; icon: ReactNode; badge?: ReactNode; children: ReactNode }) {
  return (
    <NavLink
      to={to}
      end={end}
      className={({ isActive }) =>
        cx(
          "group flex h-8 items-center gap-2.5 rounded-md px-2.5 text-[13px] font-medium transition-colors",
          isActive ? "bg-accent-soft text-accent" : "text-ink-muted hover:bg-subtle hover:text-ink",
        )
      }
    >
      <span className="shrink-0">{icon}</span>
      <span className="truncate">{children}</span>
      {badge}
    </NavLink>
  );
}

function ProjectSwitcher({
  projects,
  current,
  loading,
  onPick,
  onNew,
}: {
  projects: Project[];
  current?: Project;
  loading: boolean;
  onPick: (p: Project) => void;
  onNew: () => void;
}) {
  return (
    <Menu
      className="w-full"
      align="stretch"
      trigger={({ toggle, open }) => (
        <button
          type="button"
          onClick={toggle}
          aria-haspopup="menu"
          aria-expanded={open}
          aria-label="Project"
          className="flex h-10 w-full cursor-pointer items-center gap-2.5 rounded-lg border border-line bg-canvas px-2.5 text-left transition-colors hover:border-line-strong"
        >
          <span className="flex size-6 shrink-0 items-center justify-center rounded-md bg-subtle font-mono text-[10px] font-semibold text-ink-muted">
            {current ? current.key_prefix.slice(0, 3) : "—"}
          </span>
          <span className="min-w-0 flex-1">
            <span className="block truncate text-[13px] font-medium text-ink">
              {current?.name ?? (loading ? "Loading…" : "Choose a project")}
            </span>
          </span>
          {current && <StatusDot tone={PROJECT_TONE[current.status] ?? "ok"} pulse={current.status !== "ready" && current.status !== "error"} />}
          <IconChevronDown className="shrink-0 text-ink-faint" />
        </button>
      )}
    >
      {(close) => (
        <>
          {projects.length > 0 && <div className="px-2.5 pt-1.5 pb-1 text-[11px] font-semibold tracking-wide text-ink-faint uppercase">Projects</div>}
          {projects.map((p) => (
            <button
              key={p.id}
              type="button"
              role="menuitem"
              onClick={() => {
                close();
                onPick(p);
              }}
              className="flex w-full cursor-pointer items-center gap-2.5 rounded-md px-2.5 py-1.5 text-left text-[13px] text-ink hover:bg-subtle"
            >
              <span className="w-8 font-mono text-[11px] text-ink-faint">{p.key_prefix}</span>
              <span className="flex-1 truncate">{p.name}</span>
              {current?.id === p.id && <IconCheck className="text-accent" />}
            </button>
          ))}
          {projects.length > 0 && <div className="my-1 border-t border-line" />}
          <MenuItem
            onClick={() => {
              close();
              onNew();
            }}
          >
            <span className="flex items-center gap-2">
              <IconPlus /> New project
            </span>
          </MenuItem>
        </>
      )}
    </Menu>
  );
}

const STREAM_LABEL: Record<StreamStatus, string> = { live: "Live", connecting: "Connecting…", down: "Offline, retrying" };
const STREAM_TONE: Record<StreamStatus, Tone> = { live: "ok", connecting: "warn", down: "err" };

function SidebarFooter({ stream }: { stream: StreamStatus }) {
  const backends = useBackends();
  const [notify, setNotify] = useState(notificationsEnabled);
  return (
    <div className="flex flex-col gap-3 border-t border-line px-4 py-3.5">
      <div className="flex flex-col gap-1.5">
        {backends.data?.map((b) => (
          <NavLink
            key={b.name}
            to="/agents"
            className="flex items-center gap-2 rounded text-[12px] text-ink-muted hover:text-ink"
            title={[`${b.name} ${b.version}`.trim(), BACKEND_STATE_LABEL[b.state], b.detail, b.rate_limited_until ? `until ${dateTime(b.rate_limited_until)}` : ""]
              .filter(Boolean)
              .join(" · ")}
          >
            <BackendDot state={b.state} />
            <span className="font-medium text-ink">{b.name}</span>
            <span className="ml-auto tabular-nums">
              {b.state === "ready" || b.state === "busy" ? `${b.running}/${b.limit} running` : BACKEND_STATE_LABEL[b.state]}
            </span>
          </NavLink>
        ))}
      </div>
      <div className="flex items-center justify-between gap-2">
        <Switch
          checked={notify}
          onChange={async (v) => setNotify(await setNotifications(v))}
          label="Desktop alerts"
          title="Browser notification when a card enters Needs you"
        />
        <span className="flex items-center gap-1.5 text-[11px] text-ink-faint" title="Live updates from the server" role="status">
          <StatusDot tone={STREAM_TONE[stream]} pulse={stream === "connecting"} />
          {STREAM_LABEL[stream]}
        </span>
      </div>
    </div>
  );
}
