import { useProject } from "../hooks";
import { Spinner } from "./Badges";
import { IconAlert } from "./icons";
import { cx, ErrorText } from "./ui";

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
        cx("flex gap-2.5 border-b px-6 py-2 text-[13px]", error ? "items-start" : "items-center"),
        error ? "border-err/20 bg-err-soft text-err" : "border-info/20 bg-info-soft text-info",
      )}
    >
      {error ? <IconAlert className="mt-0.5 shrink-0" /> : <Spinner className="border-info/25 border-t-info" />}
      <b className="shrink-0 font-semibold">{label[p.status] ?? p.status}</b>
      {p.status_detail &&
        (error ? <ErrorText error={p.status_detail} className="flex-1" /> : <span className="truncate text-ink-muted">{p.status_detail}</span>)}
    </div>
  );
}
