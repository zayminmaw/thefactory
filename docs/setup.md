# Setup flows

## First run (once per machine)

1. `docker compose up -d`, then open `http://localhost:7777` (the port is a setting).
2. **Sign in to agents.** Each backend card on the Agents page shows the vendor's own sign-in command for you to run in your own terminal: `docker compose exec -u agent factory claude auth login`, or `codex login --device-auth` for Codex. `-u agent` matters: it puts the sign-in in the `agent` user's home volume, where the factory's runs look for it. You finish sign-in in your browser, then press Check. The credentials stay in the CLI's own folder. As a fallback, the card can open the same command in a terminal on the page (xterm.js over a local WebSocket). Only one such terminal runs at a time: opening another stops the first (SIGINT, then SIGTERM, then SIGKILL) and waits for it to exit. An API key in `.env` is the alternative to signing in. Runs do not load the CLI's user-level `settings.json` (see `--setting-sources` in [workspace.md](workspace.md)), so a sign-in that lives only there (an `apiKeyHelper`, or Bedrock or Vertex switched on through its `env` block) would fail every run. Check reports such a backend as not signed in and says why. Settings such as `ANTHROPIC_BASE_URL` set there are ignored by runs too.
   **Accounts.** A CLI can keep several sign-ins, for example a personal and a work Claude account. Each named account is its own CLI config folder in the agent's home: `~/.claude-<name>` through `CLAUDE_CONFIG_DIR`, `~/.codex-<name>` through `CODEX_HOME`. The `default` account is the CLI's own folder. The account picker on each card adds an account and picks the active one for the whole factory (`accounts` in `/data/settings.yaml`). The sign-in command on the card already points at the active account, e.g. `docker compose exec -u agent -e CLAUDE_CONFIG_DIR=/home/agent/.claude-work factory claude auth login`. Switching accounts re-checks sign-in and clears a rate limit, which belonged to the old account. Runs already going keep their account. The factory only sets the variable; it never reads the folder. It creates a Codex account's folder first, because `codex` will not start without it. Removing an account from the list leaves its folder in place. On the host (no container), the command runs as you, with the folder in your own home, e.g. `CLAUDE_CONFIG_DIR=~/.claude-work claude auth login`.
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
2. **Idea chat.** The Ticket Writer interviews the user (goal, users, stack preferences, must-haves) and writes `.factory/memory/project.md` plus draft cards in To do. It never drafts a scaffolding card. Once the stack is settled, it fills in the initializer card instead: the server writes a **Stack** section and up to 3 stack-specific criteria on top of the card's fixed description and criteria, dropping any criterion that repeats one already on the card (same Given and When). Each criterion records who wrote it (fixed, Ticket Writer or the user). A later turn replaces only the Stack section and the Ticket Writer's own criteria: the user's criteria stay (one that rewords a fixed criterion takes its place), as does any text they added outside the Stack section. A criterion the user edits becomes theirs. The server rewrites the card only while it is in To do and has not started; otherwise the Ticket Writer's reply says it was left alone.
3. One **initializer card** comes first and blocks the rest, following Anthropic's long-running harness pattern. It scaffolds the stack, adds a test runner and Playwright, writes `factory.yaml` commands, an `init.sh` and `CLAUDE.md`/`AGENTS.md`, and makes the first commit. It is high tier, so the user approves its plan and its push.
4. After the user merges it, the baseline is green by construction and the other cards can flow.

## Removing a project

Project setup has a **Remove project** action (`DELETE /api/projects/{id}`); the user types the project's name to confirm. The factory:

1. Stops new work on the project. If anything is running (a card stage, onboarding, the baseline check, an idea chat), it refuses unless the user chooses to cancel it (`?force=1`), then cancels it (SIGINT, then SIGTERM) and waits for it to stop. Previews stop too.
2. Deletes its own copies: `/data/projects/<name>` (clone, worktrees, reports), `/data/drafts/<name>` and the git mirror, which `factory gitd` deletes as its own user.
3. Deletes the project's records in SQLite: cards, runs, events, gates, idea chats, failure signatures and review findings.

Files go before records, so a clone left behind can never be reused by a new project with the same name. If a step fails, the project stays with an error status and no new work starts; removing it again finishes the job. The factory never touches the user's repo or checkout, the remote, branches already pushed, or anything already committed to `.factory/`. To change a project's repo URL, remove it and add it again.
