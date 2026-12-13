import { useProject } from "../hooks";

/** Shown when the current project is not ready (cloning, onboarding, error). */
export function ProjectBanner() {
  const p = useProject();
  if (!p || p.status === "ready") return null;
  const label: Record<string, string> = {
    new: "Setting up",
    cloning: "Cloning",
    onboarding: "Onboarding scan running",
    error: "Error",
  };
  return (
    <div className={`banner banner-${p.status}`} role="status">
      <b>{label[p.status] ?? p.status}</b>
      {p.status_detail && <span> · {p.status_detail}</span>}
    </div>
  );
}
