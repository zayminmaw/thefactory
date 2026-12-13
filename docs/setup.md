# Setup flows

## First run (once per machine)

1. `docker compose up -d`, then open `http://localhost:7777` (the port is a setting).
2. **Sign in to agents.** The Setup page opens a terminal in the container (xterm.js over a local WebSocket) and runs the vendor's own command: `claude` (then `/login`) or `claude setup-token`, and `codex login --device-auth`. The user completes sign-in in their browser. Credentials stay in the CLIs' own folders on named volumes. An API key in `.env` is the alternative. The same steps work from a shell: `docker compose exec factory claude`. Closing the terminal stops the command (SIGINT, then SIGTERM, then SIGKILL), which frees the terminal for the next sign-in.
3. **Check.** The factory runs a tiny prompt on each backend, records the version and model list, and shows each as ready.
4. **Push access.** An SSH deploy key with write access to the repo, mounted into a volume readable only by the Git service's OS user. Plain git push uses it; v1 needs no GitHub token.

## Existing project

1. Pick a GitHub repo or a mounted local path. The factory clones it.
2. **Onboarding scan** (a Planner run, read-only): detects languages, package manager, test, lint, typecheck and build commands, how to start the app, and existing `CLAUDE.md`/`AGENTS.md` files.
3. The factory drafts `.factory/factory.yaml` and `.factory/memory/` (project, architecture, conventions) for the user to edit on one screen.
4. **Baseline check.** The factory runs CI on the default branch. If it is red, it creates a "Fix baseline" card at the top of Ready and dispatches nothing else until that card is Done. Without a green baseline, the Fixer cannot tell its failures from old ones.
5. The setup files are committed on the setup card's branch (`factory/<KEY>`) and pushed after the user approves (high tier, because they touch `.factory/`). Until that branch is merged, cards use the saved drafts as their `factory.yaml`.
6. A repo that already has a valid `.factory/factory.yaml` skips the scan and goes straight to the baseline check. If the file exists but fails to load, the project still goes through the scan. The banner, the setup card and the approval gate say why, and the drafted `factory.yaml` replaces the broken one when the setup branch is merged.
7. If the scan finds repo hooks (`.claude/settings.json`) or MCP servers (`.mcp.json`), nothing is dispatched until the user confirms them, because `claude -p` runs them without a prompt.

## Greenfield project

1. Name the project and choose an empty GitHub repo or a new local folder.
2. **Idea chat.** The Ticket Writer interviews the user (goal, users, stack preferences, must-haves) and writes `.factory/memory/project.md` plus draft cards in To do.
3. One **initializer card** comes first and blocks the rest, following Anthropic's long-running harness pattern. It scaffolds the stack, adds a test runner and Playwright, writes `factory.yaml` commands, an `init.sh` and `CLAUDE.md`/`AGENTS.md`, and makes the first commit. It is high tier, so the user approves its plan and its push.
4. After the user merges it, the baseline is green by construction and the other cards can flow.
