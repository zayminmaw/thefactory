import { createBrowserRouter, Navigate, Outlet } from "react-router";
import { useProjectId } from "./hooks";
import { useProjects } from "./api/queries";
import { Sidebar } from "./components/Sidebar";
import { ProjectBanner } from "./components/ProjectBanner";
import { useLiveStream } from "./live/stream";
import { Board } from "./pages/Board";
import { Home, lastProject } from "./pages/Home";
import { Ideas } from "./pages/Ideas";
import { Inbox } from "./pages/Inbox";
import { MetricsPage } from "./pages/Metrics";
import { RunPage } from "./pages/Run";
import { SetupPage } from "./pages/Setup";

function Shell() {
  const stream = useLiveStream();
  const routePid = useProjectId();
  const projects = useProjects();
  // Pages outside a project (Agents) keep the last project's navigation.
  const last = lastProject();
  const pid = routePid ?? (projects.data?.some((p) => p.id === last) ? last : undefined);
  return (
    <div className="flex h-full">
      <Sidebar pid={pid} stream={stream} />
      <div className="flex min-w-0 flex-1 flex-col">
        <ProjectBanner />
        <main className="min-h-0 flex-1 overflow-auto scrollbar-thin">
          <Outlet />
        </main>
      </div>
    </div>
  );
}

/** Sends unknown project ids back home. */
function ProjectGuard() {
  const id = useProjectId();
  const projects = useProjects();
  if (projects.data && !projects.data.some((p) => p.id === id)) return <Navigate to="/" replace />;
  return <Outlet />;
}

export const router = createBrowserRouter([
  {
    element: <Shell />,
    children: [
      { index: true, element: <Home /> },
      // The sign-in terminal (xterm.js) is only needed here, so it loads on demand.
      {
        path: "agents",
        hydrateFallbackElement: <p className="p-8 text-ink-muted">Loading…</p>,
        lazy: async () => ({ Component: (await import("./pages/Agents")).Agents }),
      },
      {
        path: "p/:projectId",
        element: <ProjectGuard />,
        children: [
          { index: true, element: <Board /> },
          { path: "card/:cardId", element: <Board /> },
          { path: "inbox", element: <Inbox /> },
          { path: "ideas", element: <Ideas /> },
          { path: "setup", element: <SetupPage /> },
          { path: "metrics", element: <MetricsPage /> },
          { path: "run", element: <RunPage /> },
        ],
      },
      { path: "*", element: <Navigate to="/" replace /> },
    ],
  },
]);
