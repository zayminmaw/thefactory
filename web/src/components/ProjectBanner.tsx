import { useProject } from "../hooks";
import { Spinner } from "./Badges";
import { IconAlert } from "./icons";
import { cx } from "./ui";

/** Shown when the current project is not ready (cloning, onboarding, error). */
export function ProjectBanner() {
  const p = useProject();
  if (!p || p.status === "ready") return null;
  const label: Record<string, string> = {
    new: "Setting up the project",
    cloning: "Cloning the repository",
    onboarding: "Onboarding scan running",
    error: "Project error",
  };
  const error = p.status === "error";
  return (
    <div
      role="status"
      className={cx(
        "flex items-center gap-2.5 border-b px-6 py-2 text-[13px]",
        error ? "border-err/20 bg-err-soft text-err" : "border-info/20 bg-info-soft text-info",
      )}
    >
      {error ? <IconAlert /> : <Spinner className="border-info/25 border-t-info" />}
      <b className="font-semibold">{label[p.status] ?? p.status}</b>
      {p.status_detail && <span className="truncate text-ink-muted">{p.status_detail}</span>}
    </div>
  );
}
