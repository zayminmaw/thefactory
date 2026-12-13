import { useState } from "react";
import { Link, Navigate, useNavigate } from "react-router";
import { useBackends, useProjects } from "../api/queries";
import { BackendDot } from "../components/Badges";
import { IconArrowRight, IconCpu, IconFactory, IconPlus } from "../components/icons";
import { NewProjectDialog } from "../components/NewProjectDialog";
import { Button, cx, ErrorNote, Loading } from "../components/ui";

const LAST = "tf.lastProject";

export function rememberProject(id: number) {
  localStorage.setItem(LAST, String(id));
}

export function lastProject(): number | undefined {
  return Number(localStorage.getItem(LAST)) || undefined;
}

export function Home() {
  const projects = useProjects();
  const backends = useBackends();
  const navigate = useNavigate();
  const [creating, setCreating] = useState(false);
  if (projects.isPending) return <Loading what="projects" />;
  if (projects.error) return <ErrorNote error={projects.error} />;
  if (projects.data.length) {
    const last = lastProject();
    const p = projects.data.find((x) => x.id === last) ?? projects.data[0];
    return <Navigate to={`/p/${p.id}`} replace />;
  }
  const signedIn = backends.data?.some((b) => b.state === "ready" || b.state === "busy") ?? false;

  return (
    <div className="mx-auto flex max-w-xl flex-col items-center px-6 py-20 text-center animate-in">
      <span className="flex size-12 items-center justify-center rounded-2xl bg-accent text-accent-ink shadow-pop">
        <IconFactory size={22} />
      </span>
      <h1 className="mt-5 text-2xl font-semibold tracking-tight">Welcome to thefactory</h1>
      <p className="mt-2 text-[14px] text-ink-muted">
        Turn kanban cards into reviewed, tested branches. Your own Claude and Codex CLIs do the work; you approve the risky steps and open the PR.
      </p>

      <ol className="mt-10 flex w-full flex-col gap-3 text-left">
        <Step n={1} done={signedIn} title="Sign in to your agents" detail="Run each vendor's own sign-in flow. Credentials never leave the CLI.">
          <Link to="/agents" className="inline-flex items-center gap-1.5 text-[13px] font-medium text-accent hover:underline">
            <IconCpu /> Open Agents <IconArrowRight />
          </Link>
          <span className="flex items-center gap-3">
            {backends.data?.map((b) => (
              <span key={b.name} className="flex items-center gap-1.5 text-xs text-ink-muted">
                <BackendDot state={b.state} /> {b.name}
              </span>
            ))}
          </span>
        </Step>
        <Step n={2} title="Add a project" detail="Point the factory at a git repo. It works in its own clone, never in your checkout.">
          <Button variant="primary" onClick={() => setCreating(true)}>
            <IconPlus /> New project
          </Button>
        </Step>
      </ol>

      {creating && (
        <NewProjectDialog
          onClose={() => setCreating(false)}
          onCreated={(p) => navigate(`/p/${p.id}/${p.settings?.greenfield ? "ideas" : "setup"}`)}
        />
      )}
    </div>
  );
}

function Step({ n, done, title, detail, children }: { n: number; done?: boolean; title: string; detail: string; children: React.ReactNode }) {
  return (
    <li className="flex gap-4 rounded-xl border border-line bg-surface p-4 shadow-card">
      <span
        className={cx(
          "flex size-7 shrink-0 items-center justify-center rounded-full text-[13px] font-semibold",
          done ? "bg-ok-soft text-ok" : "bg-subtle text-ink-muted",
        )}
      >
        {done ? "✓" : n}
      </span>
      <div className="flex min-w-0 flex-1 flex-col gap-2.5">
        <div>
          <div className="text-sm font-semibold">{title}</div>
          <div className="text-[13px] text-ink-muted">{detail}</div>
        </div>
        <div className="flex flex-wrap items-center justify-between gap-3">{children}</div>
      </div>
    </li>
  );
}
