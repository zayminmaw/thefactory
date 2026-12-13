import { createBrowserRouter, Navigate, Outlet } from "react-router";
import { useProjectId } from "./hooks";
import { useProjects } from "./api/queries";
import { Header } from "./components/Header";
import { ProjectBanner } from "./components/ProjectBanner";
import { useLiveStream } from "./live/stream";
import { Board } from "./pages/Board";
import { Home } from "./pages/Home";
import { Ideas } from "./pages/Ideas";
import { Inbox } from "./pages/Inbox";
import { MetricsPage } from "./pages/Metrics";
import { SetupPage } from "./pages/Setup";

function Shell() {
  const stream = useLiveStream();
  return (
    <div className="app">
      <Header stream={stream} />
      <ProjectBanner />
      <main className="main">
        <Outlet />
      </main>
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
        hydrateFallbackElement: <p className="muted">Loading…</p>,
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
        ],
      },
      { path: "*", element: <Navigate to="/" replace /> },
    ],
  },
]);
