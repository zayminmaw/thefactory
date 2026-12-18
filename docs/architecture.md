# Architecture

One container runs a Go server, the React board, the agent CLIs and Playwright. The server is the only thing that decides what runs, computes risk, or moves cards; `factory gitd` is the only thing that touches git remotes. Agents run as child processes of the server, as the unprivileged `agent` user, inside a card's worktree.

```mermaid
flowchart TB
  B["Your browser: React board"] -->|HTTP + live stream| API
  subgraph C["Factory container (one Docker image)"]
    subgraph S["Go server"]
      API[Board API]; SCH[Scheduler]; BP[Blueprints]; AD[Agent adapters]; MEM[Memory]
      WS[Workspaces]; CI[CI runner]; PV[Previews]; GIT[Git service]
    end
    S --> DB[("SQLite: cards, runs, logs")]
    CRED["CLI logins (volumes, read by CLIs only)"] --> WT
    AD -->|spawns CLI sessions| WT["Worktrees: one per card, skills linked,<br/>claude -p / codex exec run here"]
    WT --> PREV["Card previews: app on a port per card, Playwright"]
  end
  WT -->|model calls| VAPI["Anthropic and OpenAI APIs"]
  GIT -->|git push branches| ORIGIN["User's local repo / remote"]
```

Agents never hold the push key and cannot read the database; they call the model APIs through the official CLIs and commit only inside their worktree. The CLIs' sign-in files live in the `agent` user's home volume, which only the CLIs themselves read. Each named account is a separate CLI config folder there (`CLAUDE_CONFIG_DIR`, `CODEX_HOME`); the factory picks one by setting the variable.

## Stack recommendation: Go backend, React frontend

The orchestrator is I/O-bound. It waits minutes on model calls, streams JSON lines from child processes, and writes to SQLite. Raw CPU speed barely matters. What matters is supervising many long-running processes cheaply and reliably.

| Option | Fit | Why |
| --- | --- | --- |
| **Go (recommended)** | Best | Goroutines suit many streaming child processes. Good control of process groups and signals (needed: `claude -p` should get SIGINT before SIGTERM to end a turn cleanly). Low idle memory, one static binary, a small image. Easy for contributors. |
| Rust | Good | Same performance, used by Vibe Kanban. Slower to build and harder for outside contributors. |
| TypeScript (Node or Bun) | Good | Shares types with React. Higher memory per process; process supervision is less robust. |
| Python | Weak | Easy AI tooling, but this design calls CLIs rather than SDKs, so that advantage is gone. |

Types are shared by generating a TypeScript client from an OpenAPI spec. Suggested libraries: `chi` (HTTP), a pure-Go SQLite driver (`modernc.org/sqlite`, no cgo), `coder/websocket` or SSE for live logs; React with Vite, TanStack Query and dnd-kit for drag and drop.

## Components

- **Board API**: REST for cards and projects, plus a live stream (SSE or WebSocket) for run logs and card moves. A browser that falls behind the stream is disconnected rather than silently missing events; it reconnects and refetches everything.
- **Scheduler**: a loop that finds dispatchable cards (column, dependencies, free slots) and starts the right blueprint.
- **Blueprint runner**: runs a role's fixed steps and its agent step in order (see Agent roles).
- **Agent adapters**: one per CLI (Claude Code, Codex). Each builds the command line, parses the event stream and maps exit codes and errors.
- **Workspace manager**: clones, creates and removes worktrees, links skills, writes the git exclude entries.
- **CI runner**: runs the project's own lint, typecheck, test and build commands from `.factory/factory.yaml`.
- **Preview manager**: starts the app's services (`run.services`) on free ports from the pool, in order, for card checks (then runs Playwright against the app service) and for the board's Run page (the run kit, which also streams each service's log).
- **Memory service**: reads `.factory/memory/`, assembles each run's context pack, stores ad hoc data in SQLite.
- **Git service**: runs the git CLI to fetch and rebase card branches. Pushes go through `factory gitd`, a separate process running as OS user `factory-git` that alone can read the push credentials (the GitHub token, or an SSH key for other remotes). The server asks it over a Unix socket to push one `factory/*` branch; it refuses any other ref. It also makes the few GitHub API calls the factory uses: open, read and merge pull requests whose head is a `factory/*` branch ([GitHub](github.md)). No `gh`.

## Concurrency defaults

| Limit | Default | Reason |
| --- | --- | --- |
| Agent runs at once, per backend | 2 | Anthropic's plan limits assume ordinary individual use |
| Build-stage runs at once | 2 | Each one runs CI and a preview, which use CPU and RAM |
| Read-only roles (spec check, plan, review) | Share the backend cap | Same subscription |
| Rate-limit response | Pause that backend until the reset (5 minutes when the CLI gives no time); cards wait in place; the stopped run's session is resumed (see board.md) | Claude's stream emits `rate_limit_event`, `system/api_retry` with `error: rate_limit`, or a usage-limit `result`; Codex reports it in an error message |

All limits are set in the factory-wide settings file, not the project's `factory.yaml`. The UI shows each backend's state (ready, busy, rate-limited, signed out).
