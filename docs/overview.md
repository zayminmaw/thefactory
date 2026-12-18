# Summary

**thefactory** is an open-source, self-hosted Docker app. It turns kanban cards into reviewed, tested branches pushed to the user's own git remote, by running the user's own Claude Code and Codex CLIs through fixed roles and gates. The human acts only as Product Owner (writes and accepts cards) and Gatekeeper (answers questions, approves risky plans and pushes). Low-risk cards push themselves once every automated gate passes. With a GitHub token the factory opens a pull request for every pushed card; the user merges it, unless the project turns on auto-merge for low tier or dark factory mode ([GitHub](github.md)).

The core design rule, taken from Stripe, Anthropic and OpenAI practice: **deterministic code owns the pipeline; agents only fill the steps that need judgment.** The factory, not an agent, creates worktrees, runs CI, pushes branches and moves cards.

## Goals (v1)

- Run locally with `docker compose up`, then open the board at `localhost:7777`.
- Use the user's own subscriptions or API keys for Claude Code and Codex, within each vendor's terms.
- Work on both a new (greenfield) project and an existing repo.
- Give each card its own git worktree, branch, local CI run, AI review, Playwright check and preview.
- Keep durable knowledge in the repo (`.factory/memory/`) and run data in SQLite.
- Ship the factory's own skills in `factory-skills/` and link them into each worktree.

## Non-goals (v1)

- Multi-user accounts, hosted SaaS, or billing.
- Gemini CLI, OpenCode and other backends (the adapter interface leaves room for them).
- A container per card (each card gets a worktree in one container).
- Two-way sync with GitHub Issues, Jira or Linear, and any use of the GitHub API or gh. v1 uses only the git CLI; the user opens PRs.
- Deploying to production. The Release role stops at a local preview and a changelog.
- A "dark factory" where nothing needs human review. Medium- and high-risk work always passes a human gate.

## Decisions already made

| Topic | Decision |
| --- | --- |
| Product name | thefactory |
| License | Apache-2.0 |
| Projects | Several per instance, switched from the board header |
| Agent CLIs | Claude Code and Codex CLI |
| Card source of truth | The factory's own SQLite board |
| Persistent memory | Markdown files in the target repo under `.factory/memory/` |
| Ad hoc memory | SQLite inside the factory volume |
| CI | Local, run by the factory inside the container |
| Git | The `git` CLI for every git operation. The GitHub REST API only for pull requests (open, read, merge), called by `factory gitd` with the user's token. No `gh` |
| Push and PR | Low risk pushes its branch automatically; medium and high wait for the Gatekeeper. With a GitHub token the factory opens the PR; the user merges it unless auto-merge (low tier) or dark factory mode is on |
| Isolation | One container, one git worktree per card |
| Preview | Local preview on a port per card, checked with Playwright |
| Frontend | React |
| Backend | Go (recommended, see Architecture) |
| OS users | Three users in the one container. `factory` runs the server and owns the database. `agent` runs the agent CLIs, CI, previews and every git command inside a project (the server starts them with `sudo -u agent`). `factory-git` runs `factory gitd`, the only process that can read the push key |
| Push helper | `factory gitd` keeps a bare mirror per project. It fetches upstream into the mirror (the working clone's `origin`), and on request fetches one `factory/*` branch from the working clone and pushes it upstream. It never runs git inside a repo an agent can write. Its Unix socket is open to the `factory` user only |
| Handoff files | `.factory/run/` is exempt from protected paths and from the high-tier path rule |
| Turn limits | Enforced by the adapter, which counts assistant turns in the event stream and cancels the run past the limit (`claude` has no `--max-turns` flag as of 2.1.346) |
| Remote push | Bind-mounted local repos need no credential. GitHub uses one fine-grained token held by `factory gitd` ([GitHub](github.md)); other remotes use an optional SSH key in `./keys` |
