import { useState } from "react";
import { NavLink, useNavigate } from "react-router";
import { useBackends, useGates, useProjects } from "../api/queries";
import { useProjectId } from "../hooks";
import type { StreamStatus } from "../live/stream";
import { notificationsEnabled, setNotifications } from "../live/notify";
import { BACKEND_STATE_LABEL, StatusDot } from "./Badges";
import { NewProjectDialog } from "./NewProjectDialog";
import { dateTime } from "../lib/format";

export function Header({ stream }: { stream: StreamStatus }) {
  const projects = useProjects();
  const pid = useProjectId();
  const navigate = useNavigate();
  const [creating, setCreating] = useState(false);
  const gates = useGates(pid);
  const backends = useBackends();
  const [notify, setNotify] = useState(notificationsEnabled);

  const base = pid ? `/p/${pid}` : "";
  return (
    <header className="header">
      <div className="header-row">
        <NavLink to="/" className="brand">
          thefactory
        </NavLink>
        <select
          className="project-switch"
          aria-label="Project"
          value={pid ?? ""}
          onChange={(e) => e.target.value && navigate(`/p/${e.target.value}`)}
        >
          <option value="" disabled>
            {projects.isPending ? "Loading…" : "Choose a project"}
          </option>
          {projects.data?.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
        <button className="small" onClick={() => setCreating(true)}>
          New project
        </button>

        <nav className="nav">
          {pid && (
            <>
              <NavLink to={base} end>
                Board
              </NavLink>
              <NavLink to={`${base}/inbox`}>
                Needs you{" "}
                <span className={`count${gates.data?.length ? " count-hot" : ""}`}>{gates.data?.length ?? 0}</span>
              </NavLink>
              <NavLink to={`${base}/ideas`}>New idea</NavLink>
              <NavLink to={`${base}/setup`}>Setup</NavLink>
              <NavLink to={`${base}/metrics`}>Metrics</NavLink>
            </>
          )}
          <NavLink to="/agents">Agents</NavLink>
        </nav>

        <div className="header-right">
          <div className="backend-chips">
            {backends.data?.map((b) => (
              <NavLink
                key={b.name}
                to="/agents"
                className={`backend-chip state-${b.state}`}
                title={[
                  `${b.name} ${b.version}`.trim(),
                  BACKEND_STATE_LABEL[b.state],
                  b.detail,
                  b.rate_limited_until ? `until ${dateTime(b.rate_limited_until)}` : "",
                ]
                  .filter(Boolean)
                  .join(" · ")}
              >
                <StatusDot state={b.state} />
                {b.name}
                <span className="muted">
                  {b.state === "ready" || b.state === "busy" ? `${b.running}/${b.limit}` : BACKEND_STATE_LABEL[b.state]}
                </span>
              </NavLink>
            ))}
          </div>
          <label className="check small" title="Browser notification when a card enters Needs you">
            <input
              type="checkbox"
              checked={notify}
              onChange={async (e) => setNotify(await setNotifications(e.target.checked))}
            />
            notify
          </label>
          <span className={`stream stream-${stream}`} title={`Live updates: ${stream}`}>
            <StatusDot state={stream} />
          </span>
        </div>
      </div>
      {creating && (
        <NewProjectDialog
          onClose={() => setCreating(false)}
          onCreated={(p) => {
            setCreating(false);
            navigate(`/p/${p.id}/${p.settings?.greenfield ? "ideas" : "setup"}`);
          }}
        />
      )}
    </header>
  );
}
