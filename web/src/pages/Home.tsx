import { useState } from "react";
import { Navigate, useNavigate } from "react-router";
import { useProjects } from "../api/queries";
import { ErrorNote, Loading } from "../components/Evidence";
import { NewProjectDialog } from "../components/NewProjectDialog";

const LAST = "tf.lastProject";

export function rememberProject(id: number) {
  localStorage.setItem(LAST, String(id));
}

export function Home() {
  const projects = useProjects();
  const navigate = useNavigate();
  const [creating, setCreating] = useState(false);
  if (projects.isPending) return <Loading what="projects" />;
  if (projects.error) return <ErrorNote error={projects.error} />;
  if (projects.data.length) {
    const last = Number(localStorage.getItem(LAST));
    const p = projects.data.find((x) => x.id === last) ?? projects.data[0];
    return <Navigate to={`/p/${p.id}`} replace />;
  }
  return (
    <div className="empty">
      <h1>Welcome to thefactory</h1>
      <p>
        Turn kanban cards into reviewed, tested branches. First sign in to your agents on the{" "}
        <a href="/agents" onClick={(e) => (e.preventDefault(), navigate("/agents"))}>
          Agents
        </a>{" "}
        page, then add a project.
      </p>
      <button className="primary" onClick={() => setCreating(true)}>
        New project
      </button>
      {creating && (
        <NewProjectDialog
          onClose={() => setCreating(false)}
          onCreated={(p) => navigate(`/p/${p.id}/${p.settings?.greenfield ? "ideas" : "setup"}`)}
        />
      )}
    </div>
  );
}
