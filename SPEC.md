# thefactory spec

Dec 12, 2026 · @Zay Min Maw

## Summary

**thefactory** is an open-source, self-hosted Docker app. It turns kanban cards into reviewed, tested branches pushed to the user's own git remote, by running the user's own Claude Code and Codex CLIs through fixed roles and gates. The human acts only as Product Owner (writes and accepts cards) and Gatekeeper (answers questions, approves risky plans and pushes). Low-risk cards push themselves once every automated gate passes. In v1 the user always opens and merges the pull request.

The core design rule, taken from Stripe, Anthropic and OpenAI practice: **deterministic code owns the pipeline; agents only fill the steps that need judgment.** The factory, not an agent, creates worktrees, runs CI, pushes branches and moves cards.

### Goals (v1)

- Run locally with `docker compose up`, then open the board at `localhost:7777`.
- Use the user's own subscriptions or API keys for Claude Code and Codex, within each vendor's terms.
- Work on both a new (greenfield) project and an existing repo.
- Give each card its own git worktree, branch, local CI run, AI review, Playwright check and preview.
- Keep durable knowledge in the repo (`.factory/memory/`) and run data in SQLite.
- Ship the factory's own skills in `factory-skills/` and link them into each worktree.

### Non-goals (v1)

- Multi-user accounts, hosted SaaS, or billing.
- Gemini CLI, OpenCode and other backends (the adapter interface leaves room for them).
- A container per card (each card gets a worktree in one container).
- Two-way sync with GitHub Issues, Jira or Linear, and any use of the GitHub API or gh. v1 uses only the git CLI; the user opens PRs.
- Deploying to production. The Release role stops at a local preview and a changelog.
- A "dark factory" where nothing needs human review. Medium- and high-risk work always passes a human gate.

### Decisions already made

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
| Git | v1 is local-only: the `git` CLI only, no `gh` and no GitHub API |
| Push and PR | Low risk pushes its branch automatically; medium and high wait for the Gatekeeper. The user opens and merges the PR |
| Isolation | One container, one git worktree per card |
| Preview | Local preview on a port per card, checked with Playwright |
| Frontend | React |
| Backend | Go (recommended, see Architecture) |
| OS users | Three users in the one container. `factory` runs the server and owns the database. `agent` runs the agent CLIs, CI, previews and every git command inside a project (the server starts them with `sudo -u agent`). `factory-git` runs `factory gitd`, the only process that can read the push key |
| Push helper | `factory gitd` keeps a bare mirror per project. It fetches upstream into the mirror (the working clone's `origin`), and on request fetches one `factory/*` branch from the working clone and pushes it upstream. It never runs git inside a repo an agent can write. Its Unix socket is open to the `factory` user only |
| Handoff files | `.factory/run/` is exempt from protected paths and from the high-tier path rule |
| Turn limits | Enforced by the adapter, which counts assistant turns in the event stream and cancels the run past the limit (`claude` has no `--max-turns` flag as of 2.1.346) |
| Remote push | M0 supports bind-mounted local repos only (no key needed). Remote push with an SSH deploy key arrives in M1 |

## How others build software factories

The published factories share one pattern: a board or tracker acts as the state machine, each task gets an isolated workspace, fixed steps wrap the agent steps, and humans own the gates. The table lists what each system teaches this design.

| System | What it does | What we take from it |
| --- | --- | --- |
| [OpenAI Symphony](https://github.com/openai/symphony/blob/main/SPEC.md) (spec + Elixir reference) | Uses a tracker such as Linear as the control plane. Gives each issue its own workspace, restarts stalled agents and retries failures with exponential backoff. | Board as state machine; a global concurrency cap plus a per-state cap; workspace hooks (`after_create`, `before_run`, `after_run`, `before_remove`); tracker credentials never reach the agent process. |
| [Stripe Minions](https://stripe.dev/blog/minions-stripes-one-shot-end-to-end-coding-agents-part-2) | "Blueprints" mix deterministic nodes (run linters, push) with agentic nodes (implement, fix CI). Runs in isolated devboxes. | Every role runs inside a blueprint; lint and test run as fixed steps before any push. One write-up reports Stripe caps CI retries at 2 rounds ([MintMCP](https://www.mintmcp.com/blog/stripe-minions-explained)). |
| [Anthropic harness design](https://anthropic.com/engineering/harness-design-long-running-apps) | Planner, generator and a separate evaluator. The evaluator tests the running app with Playwright, and agents hand off through files. | Independent Reviewer; Playwright verification; file-based handoffs (`plan.md`, `review.json`). |
| [Anthropic long-running harness](https://www.anthropic.com/news/effective-harnesses-for-long-running-agents) | An initializer session sets up `init.sh`, a progress file and a first commit; later sessions work from them. | The greenfield "initializer card" and the per-card progress notes. |
| [StrongDM factory](https://simonwillison.net/2026/feb/7/software-factory/) | Keeps acceptance "scenarios" outside the codebase as a holdout set, because agents gamed narrow tests. | Test Author contract tests are locked; an optional holdout mode keeps E2E tests out of the implementer's view. |
| [Mastra Factory](https://mastra.ai/blog/announcing-mastra-factory-beta) | Configurable board (Intake, Triage, Planning, Build, Review, Done); each stage runs as a skill, in manual or auto mode. | One skill per role; a per-column manual/auto switch. |
| [Vibe Kanban](https://github.com/BloopAI/vibe-kanban) | Kanban over Claude Code and Codex, with a git worktree per task. The company shut down in April 2026 and the project continues as community open source ([announcement](https://vibekanban.com/blog/shutdown)). | Worktree per card, pinned CLI versions, diff review in the UI. Note that a free local tool could not sustain a company. |
| [Addy Osmani, "Software Factories"](https://addyosmani.com/blog/software-factories/) | A factory is many harnessed loops fed by a queue and drained through a review gate. Verification speed is the real limit. | Autonomy per tier is capped by how well that tier can be verified; the "Needs you" column makes human review capacity visible. |
| [Beads](https://github.com/steveyegge/beads) | Git-backed issue tracker used as persistent agent memory. | Memory lives in git as plain files that agents can read and diff. |

Two lessons recur across these sources. First, a separate reviewer beats self-review: Anthropic found it easier to make a standalone evaluator skeptical than to make a generator critical of its own work. Second, harness parts should be retested as models improve; Anthropic dropped its sprint construct when a newer model no longer needed it.

## Subscription and licensing compliance

The factory may run the **unmodified official CLIs** that the user has signed into themselves. It must never handle, store or proxy their credentials. This rule shapes the whole adapter layer.

### Anthropic (Claude Code)

Per the [Claude Code legal and compliance page](https://code.claude.com/docs/en/legal-and-compliance):

- Allowed: an end user signing in to the unmodified Claude Code binary with their own subscription, including when a platform hosts Claude Code.
- Not allowed: a third-party app offering Claude.ai login, routing requests through a user's Free/Pro/Max/Ultra plan on their behalf, or collecting, storing or intermediating Claude.ai credentials or session tokens. Sign-in must finish through Anthropic's own flow.
- Products built on the Agent SDK should use API keys. **The factory therefore spawns the `claude` CLI, not the Agent SDK, for subscription users.**
- Plan limits "assume ordinary, individual usage". The factory defaults to low concurrency (see Architecture).
- The binary must not be modified, and its built-in sign-in methods must not be removed.
- Naming: you may say the product "runs Claude Code", but you may not use the Claude Code or Anthropic names or logos in the product's name or logo.

What this means for the factory:

| Rule | How the factory complies |
| --- | --- |
| Sign-in through Anthropic's flow | Setup opens a terminal in the container running `claude` (interactive `/login`) or `claude setup-token`. The CLI stores its own credentials in a Docker volume that it alone reads. |
| No credential handling | The factory never reads, copies or logs `~/.claude` or `CLAUDE_CODE_OAUTH_TOKEN`. It only checks login state by running the CLI. |
| API key path | Users may set `ANTHROPIC_API_KEY` in `.env`. That usage is billed to them. |
| `--bare` mode | Not used with subscriptions. Per the [headless docs](https://code.claude.com/docs/en/headless), bare mode ignores claude.ai login and `CLAUDE_CODE_OAUTH_TOKEN`. Allowed only with an API key. |
| One person per instance | The factory is single-user. Shared instances that pool one subscription are out of scope and documented as unsupported. |

### OpenAI (Codex CLI)

- Codex supports ChatGPT sign-in for subscription access and API keys for usage-based access ([Codex auth](https://learn.chatgpt.com/docs/auth)).
- In a container, sign in with `codex login --device-auth`. Device-code login must first be turned on in ChatGPT security settings (or by a workspace admin).
- Codex caches credentials in `~/.codex/auth.json` and refreshes them during use. OpenAI documents reusing that file on trusted CI runners ([Codex CI/CD auth](https://developers.openai.com/codex/auth/ci-cd-auth)). The factory keeps it in a volume and never reads it.
- Open item: confirm OpenAI's current terms on unattended, parallel `codex exec` runs under a ChatGPT plan before v1 ships. The research found no Codex-specific rule.

### Project license

**Apache-2.0.** It is as permissive as MIT, but it adds an explicit patent grant from every contributor and ends that grant for anyone who sues over patents. That matters for a tool that runs AI-written code and invites outside contributors. It also requires modified files to be marked, so forks stay traceable. Trade-off: Apache-2.0 code cannot be combined with GPLv2-only projects (it can with GPLv3). A switch to MIT stays possible only while you are the sole copyright holder, so decide before taking outside PRs, or require a CLA.

## Architecture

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

Agents never hold the push key and cannot read the database; they call the model APIs through the official CLIs and commit only inside their worktree. The CLIs' sign-in files live in the `agent` user's home volume, which only the CLIs themselves read.

### Stack recommendation: Go backend, React frontend

The orchestrator is I/O-bound. It waits minutes on model calls, streams JSON lines from child processes, and writes to SQLite. Raw CPU speed barely matters. What matters is supervising many long-running processes cheaply and reliably.

| Option | Fit | Why |
| --- | --- | --- |
| **Go (recommended)** | Best | Goroutines suit many streaming child processes. Good control of process groups and signals (needed: `claude -p` should get SIGINT before SIGTERM to end a turn cleanly). Low idle memory, one static binary, a small image. Easy for contributors. |
| Rust | Good | Same performance, used by Vibe Kanban. Slower to build and harder for outside contributors. |
| TypeScript (Node or Bun) | Good | Shares types with React. Higher memory per process; process supervision is less robust. |
| Python | Weak | Easy AI tooling, but this design calls CLIs rather than SDKs, so that advantage is gone. |

Types are shared by generating a TypeScript client from an OpenAPI spec. Suggested libraries: `chi` (HTTP), a pure-Go SQLite driver (`modernc.org/sqlite`, no cgo), `coder/websocket` or SSE for live logs; React with Vite, TanStack Query and dnd-kit for drag and drop.

### Components

- **Board API**: REST for cards and projects, plus a live stream (SSE or WebSocket) for run logs and card moves.
- **Scheduler**: a loop that finds dispatchable cards (column, dependencies, free slots) and starts the right blueprint.
- **Blueprint runner**: runs a role's fixed steps and its agent step in order (see Agent roles).
- **Agent adapters**: one per CLI (Claude Code, Codex). Each builds the command line, parses the event stream and maps exit codes and errors.
- **Workspace manager**: clones, creates and removes worktrees, links skills, writes the git exclude entries.
- **CI runner**: runs the project's own lint, typecheck, test and build commands from `.factory/factory.yaml`.
- **Preview manager**: starts the app on a free port per card and runs Playwright against it.
- **Memory service**: reads `.factory/memory/`, assembles each run's context pack, stores ad hoc data in SQLite.
- **Git service**: runs the git CLI to fetch and rebase card branches. Pushes go through `factory gitd`, a separate process running as OS user `factory-git` that alone can read the push credential (an SSH deploy key). The server asks it over a Unix socket to push one `factory/*` branch; it refuses any other ref. No GitHub API or gh in v1.

### Concurrency defaults

| Limit | Default | Reason |
| --- | --- | --- |
| Agent runs at once, per backend | 2 | Anthropic's plan limits assume ordinary individual use |
| Build-stage runs at once | 2 | Each one runs CI and a preview, which use CPU and RAM |
| Read-only roles (spec check, plan, review) | Share the backend cap | Same subscription |
| Rate-limit response | Pause that backend; cards wait in place | Claude's stream emits `system/api_retry` events with `error: rate_limit` |

All limits are set in the factory-wide settings file, not the project's `factory.yaml`. The UI shows each backend's state (ready, busy, rate-limited, signed out).

## Board and card lifecycle

Recommended columns: **To do → Ready → Planning → Building → Review → Verifying → Done**, plus a **Needs you** column. Compared with your list, this splits Planning out of In Progress and adds one place where every human gate lands.

- **Planning gets its own column** because a plan is the riskiest step and can be the slowest. It is also where high-risk cards stop for plan approval.
- **Needs you** gathers every card waiting on a human: spec questions, plan approval, push approval, and escalations. Verification capacity is the factory's real bottleneck, so the human queue must be visible in one place, not hidden as badges across six columns.
- **Blocked** is a badge, not a column (for example, waiting on a dependency card).

```mermaid
flowchart TB
  TODO[To do] -->|Spec Checker passes| READY[Ready]
  READY -->|slot free, deps done| PLAN[Planning]
  PLAN -->|plan ready| BUILD[Building]
  BUILD -->|CI green| REV[Review]
  REV -->|review findings, max 2 rounds| BUILD
  REV -->|Reviewer passes| VER[Verifying]
  VER -->|low risk: auto-push| DONE[Done]
  TODO -.->|spec questions| NY[["Needs you<br/>human answers, approves or rejects;<br/>card returns to the column that asked"]]
  PLAN -.->|high risk: plan approval| NY
  BUILD -.->|Fixer out of tries| NY
  REV -.->|review rounds used up| NY
  VER -.->|medium/high: push approval| NY
  NY -->|push approved| DONE
```

Solid arrows are the automatic path. Dashed arrows are escalations into Needs you, and only medium- and high-risk pushes must pass through it.

| Column | Who acts | Enters when | Leaves when |
| --- | --- | --- | --- |
| To do | Product Owner, Ticket Writer | A card is written or generated | PO drags it to Ready, which starts the Spec Checker |
| Ready | Scheduler | Spec Checker passes | Dependencies are Done and a slot is free |
| Planning | Planner, then Test Author (if on) | Dispatched | Plan is written. Low/medium go to Building; high goes to Needs you |
| Building | Implementer, local CI, Fixer | Plan accepted | CI is green, or Fixer used all 3 tries (goes to Needs you) |
| Review | Reviewer | CI green | Reviewer passes, or sends findings back to Building (max 2 rounds, then Needs you) |
| Verifying | Fixed steps, Release | Review passes | Full suite, preview and Playwright pass. Low risk pushes its branch and goes to Done; medium/high go to Needs you |
| Needs you | Gatekeeper | Any gate or escalation | The human answers, approves or rejects; the card returns to the column that asked |
| Done | — | Branch pushed; the user opens the PR. A later git fetch adds a Merged badge once the branch lands | — |

Each column has an **auto/manual switch** (as in Mastra Factory). In manual mode a card waits for a human drag before the stage's agent runs. Defaults: every column on auto, except To do → Ready, which is always a human drag.

### Card fields

- Title, description, **acceptance criteria** (a list of Given/When/Then lines, each with an id such as `AC-1`)
- Type (feature, bug, chore, spike), priority, labels, dependencies (`blocked_by`)
- Risk tier (set by the Planner, can only be raised by rules or the human)
- Backend override per role (optional)
- Thread: questions from agents and answers from the human
- Linked artifacts: `plan.md`, test contract, diff, CI logs, review verdict, Playwright report, preview URL, changelog entry

### Rules the scheduler enforces

- A card in Ready is dispatched only when all `blocked_by` cards are Done.
- One active run per card. Moving a card by hand cancels its run (SIGINT, then SIGTERM after a grace period).
- A run that emits no events for 10 minutes is marked stalled, stopped, and retried once with backoff, then sent to Needs you.
- Every move is an event in SQLite, so the board can be replayed and audited.

## Agent roles

Each role is a **blueprint**: fixed steps around one agent step. Each agent step is a fresh CLI session started with a role skill (`/factory-<role>`), a context pack file, and a tool allowlist. No role can see another role's transcript; roles share only files.

### Core pipeline

| # | Role | Input (context pack) | Output | Tools allowed | Model tier | Fixed steps around it |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | Spec Checker | Card text, AC, repo summary | `spec.json`: pass, or a list of questions | Read-only | Small | Before: lint the card (has AC, has type). After: post questions to the thread and move the card to Needs you |
| 2 | Planner | Card, AC, repo, `.factory/memory/` | `plan.md` (steps, files touched, test plan, risk tier with reasons) | Read-only + write `plan.md` | Strong | After: compute the rule-based tier; final tier = max(planner, rules) |
| 3 | Implementer | Card, AC, `plan.md`, contract tests | Commits on `factory/<card-id>` | Edit, Bash in worktree | Mid | Before: create worktree, run setup hook. After: check protected paths, run local CI |
| 4 | Fixer | CI failure log (trimmed), diff, `plan.md` | One fix commit per try | Edit, Bash in worktree | Mid | Loop: run CI → Fixer → CI, max 3 tries. Stop early if the same failure signature repeats twice |
| 5 | Reviewer | Card, AC, `plan.md`, diff vs base, CI summary. **Not** the implementer's transcript or notes | `review.json`: pass/fail, findings with file, line, severity, AC id | Read-only + run tests | Strong, ideally the other vendor | After: fail → findings go back to the Implementer, max 2 rounds |

### Optional roles

| # | Role | When it runs | Output |
| --- | --- | --- | --- |
| 6 | Ticket Writer | From the "New idea" chat panel | Draft cards in To do, each with AC. Never moves them to Ready |
| 7 | Test Author | After Planning, before Building, when the card or project turns it on | Playwright E2E tests mapped to AC ids, committed first. They must fail before code exists (a quick run checks this) |
| 8 | Librarian | Every N completed runs (default 20) or on demand | A proposal card in Needs you with a diff to `CLAUDE.md`, `AGENTS.md`, `.factory/memory/` or a skill override |
| 9 | Release | In Verifying, after checks pass | A changelog entry, a running local preview and a smoke-check result |

### Rules that keep roles honest

- **Reviewer independence.** A new session with only the files listed above. The default sets the Reviewer to the other backend (Codex reviews Claude's code and vice versa) when both are signed in.
- **Locked contract tests.** After the Test Author commits, the factory records the hash of each test file. If the Implementer or Fixer changes one, the run fails. Only the human can unlock a test.
- **Optional holdout mode.** As at StrongDM, E2E tests can stay outside the worktree and run only in Verifying, so the Implementer cannot write code that targets them.
- **No questions mid-run.** Agent steps run non-interactively. Claude runs with `--permission-prompts none`, which removes `AskUserQuestion`. A role that needs input writes `questions.json`; the factory posts it to the card thread and moves the card to Needs you.
- **Structured outputs.** Spec Checker, Planner and Reviewer return JSON. Claude Code supports `--json-schema` with `--output-format json`; Codex supports `codex exec --output-schema <file>`. Invalid JSON counts as a failed run.
- **Budgets.** Each role has a turn limit (counted by the adapter from the event stream) and, for API-key users, a `--max-budget-usd` cap. `--output-format json` reports `total_cost_usd` (a client-side estimate), which is stored per run.

### Model mapping

Roles name a tier, not a model. `factory.yaml` maps tiers to each backend's models, so users can change them without code changes. Example defaults: Claude `small = haiku`, `mid = sonnet`, `strong = opus`; Codex tiers set from its own model list at setup.

## Risk tiers and human gates

The tier decides how much the human sees. Final tier = the higher of the Planner's tier and the rule-based tier. Rules can raise a tier; nothing an agent says can lower it. The rule check runs twice: once on the plan, and again on the real diff in Review.

| Tier | Typical work | Plan approval | Push |
| --- | --- | --- | --- |
| Low | Copy, styles, small isolated fixes, tests only | No | Automatic when CI, Review and Verifying all pass |
| Medium | New feature inside existing modules, a few files | No | Gatekeeper approves in Needs you |
| High | Auth, payments, data migrations, public APIs, dependencies, infra | Yes, before Building | Gatekeeper approves in Needs you |

### Rule-based tier (defaults, editable in `factory.yaml`)

- **High** if the diff touches: migration folders, auth or payment paths, `Dockerfile`, CI config, `.env*` templates, dependency manifests or lockfiles, `.factory/` (except the handoff folder `.factory/run/`), `CLAUDE.md`, `AGENTS.md`, or any path listed under `risk.high_paths`.
- **At least medium** if the diff changes more than 10 files or 300 lines, adds a new top-level module, or deletes any test.
- **Low** otherwise, if the Planner also said low.

### Gates in Needs you

| Gate | Raised by | Human actions |
| --- | --- | --- |
| Spec questions | Spec Checker | Answer in the thread (returns to Ready and re-checks), or edit the card |
| Plan approval | High tier | Approve, edit `plan.md` and approve, or reject with a comment (re-plans) |
| Push approval | Medium and high tier | Push, request changes (back to Building with the comment), or close |
| Fixer exhausted | Building | Give a hint and retry, take over by hand, or close |
| Review rounds exhausted | Review | Overrule the Reviewer, add a hint, or close |
| Memory proposal | Librarian | Accept (opens a PR or commits), edit, or reject |

Every gate shows the evidence on one screen: the card, the plan, the diff, CI output, review findings, the Playwright report and the preview link. Nothing reaches the default branch except through a PR the user opens and merges, so the user's own review is the final gate for every tier.

## Worktrees, skills and CLI adapters

### The factory owns its own clone

The factory never works in the user's checkout. It keeps its own clone in a Docker volume and treats the user's repo as `origin`:

- **Repo with a remote (GitHub or any git host)**: git clone it, then git push each card branch to origin. The user opens and merges the PR on their host.
- **Local-only repo**: bind-mount it at `/mnt/source/<name>`, clone from that path, and push card branches (`factory/<card-id>`) back into it. Git refuses a push only to the branch checked out in a non-bare repo, and the factory never pushes to that branch. The user reviews and merges the card branch locally.

Why: git worktrees store absolute paths. Worktrees made inside the container but registered in the host checkout would point at paths that do not exist on the host. A private clone avoids that and keeps agents away from the user's uncommitted work.

### Per-card worktree

```
/data/projects/<project>/repo                    # factory clone (main worktree)
/data/projects/<project>/worktrees/<card-id>/    # one per card, branch factory/<card-id>
    .claude/skills/factory-*  -> /opt/factory/factory-skills/*   (symlinks)
    .agents/skills/factory-*  -> /opt/factory/factory-skills/*   (symlinks)
    .factory/run/<run-id>/context.md, plan.md, review.json ...   (handoff files)
```

Lifecycle hooks, as in Symphony: `after_create` (install dependencies, e.g. `pnpm install`), `before_run`, `after_run`, `before_remove`. Each has a timeout (default 10 minutes for `after_create`, 60 seconds for the rest). Worktrees of Done cards are removed after 24 hours; branches are kept until a git fetch shows them merged.

### Skills injection

Your plan (link `factory-skills/` into `.claude/skills/`) works, with three additions:

1. **Link into two folders.** Claude Code reads `.claude/skills/`. Codex reads `.agents/skills/` from the working directory up to the repo root. Both follow symlinks ([Claude skills docs](https://code.claude.com/docs/en/skills), [Codex skills docs](https://learn.chatgpt.com/docs/build-skills)).
2. **Hide the links from git.** Add `.claude/skills/factory-*`, `.agents/skills/factory-*` and `.factory/run/` to the clone's `.git/info/exclude`. That file is shared by all worktrees, so it is written once per project. The user's `.gitignore` is never changed.
3. **Prefix every factory skill `factory-`.** This avoids name clashes with the repo's own skills, which still load alongside.

Use **symlinks, not copies**. `/opt/factory/factory-skills` is part of the image and read-only, so an agent cannot edit the factory's skills. A project can override a factory skill by adding `.factory/skills/factory-<name>/`; the workspace manager links the override instead.

Skill layout in the factory repo:

```
factory-skills/
  factory-spec-check/SKILL.md
  factory-plan/SKILL.md        (+ templates/plan.md)
  factory-implement/SKILL.md   (also used for rebase-conflict runs)
  factory-fix-ci/SKILL.md
  factory-review/SKILL.md      (+ schema/review.json)
  factory-write-tickets/SKILL.md
  factory-author-tests/SKILL.md
  factory-librarian/SKILL.md
  factory-release/SKILL.md
  factory-onboard/SKILL.md     (existing-repo onboarding scan)
  factory-principle-*/         (24 vendored pstack principles, unchanged)
  factory-tdd/                 (vendored from mattpocock/skills, unchanged)
```

The role skills adapt [mattpocock/skills](https://github.com/mattpocock/skills) and pstack ([cursor/plugins](https://github.com/cursor/plugins/tree/main/pstack), Lauren Tan) into non-interactive, single-shot versions; both are MIT, credited in `THIRD_PARTY_NOTICES.md`. Read-only roles return questions in their JSON output; edit roles write `.factory/run/<run-id>/questions.json`.

Each `SKILL.md` has `name` and `description` frontmatter, which both CLIs require or recommend. Claude-only fields (`allowed-tools`, `context: fork`) are ignored by Codex, so tool limits are set by the adapter's command line, not the skill.

### Adapter contract

Every backend adapter implements the same Go interface:

```go
type Backend interface {
    Status(ctx) (BackendStatus, error)          // signed in? rate-limited?
    Run(ctx, RunSpec) (<-chan Event, error)     // start one non-interactive session
    Cancel(runID string) error                  // SIGINT, then SIGTERM after grace
}

type RunSpec struct {
    Role, Worktree, Prompt, ContextFile string
    ModelTier   string        // small | mid | strong
    Tools       ToolPolicy    // read-only | edit | edit+bash
    MaxTurns    int
    OutputSchema string       // JSON Schema for structured roles
}
```

**Claude Code adapter** (from the [headless docs](https://code.claude.com/docs/en/headless)):

- `claude -p "/factory-<role> ..." --output-format stream-json --verbose --model <alias> --permission-mode <mode> --allowedTools <list> --permission-prompts none`
- Read-only roles: `--permission-mode dontAsk` with an allowlist of read tools. Edit roles: `acceptEdits` plus `Bash(...)` rules for the project's commands, or `bypassPermissions` inside the container (the CLI refuses this as root, so the container runs as a non-root user).
- Without `--bare`, `claude -p` runs the repo's `.claude/settings.json` hooks and `.mcp.json` servers with no trust prompt. That is acceptable for the user's own repos and is called out in setup.
- Parse `system/init` (to confirm skills and model loaded), `system/api_retry` (rate limits) and the final `result` (cost, session id). Exit code 0 means success.

**Codex adapter**: `codex exec --json` in the worktree, with sandbox and approval settings per tool policy. Exact flags are pinned against the Codex version in the image and covered by adapter tests.

**Version pinning**: both CLIs are installed at fixed versions in the image, with auto-update off (`DISABLE_AUTOUPDATER=1` for Claude Code). Upgrades ship as new factory releases after the adapter tests pass. Vibe Kanban follows the same practice.

## Memory layer

The line between the two stores: **knowledge that should outlive the factory goes in git; what happened during runs goes in SQLite.** Agents never write memory directly. The factory assembles what each run reads, and memory changes reach git only through a reviewed commit.

### Persistent memory: files in the target repo

```
.factory/
  factory.yaml          # commands, risk rules, role mapping (see Data model)
  memory/
    project.md          # what the product is, users, non-goals
    architecture.md     # modules, boundaries, data flow
    conventions.md      # naming, patterns, testing rules
    decisions/          # one ADR per file: 0001-use-postgres.md
    gotchas.md          # known traps ("run migrations before seed")
    glossary.md
  skills/               # optional project overrides of factory skills
CLAUDE.md               # short; points to .factory/memory/ (Claude Code reads it)
AGENTS.md               # same pointers for Codex
```

- Written in three ways only: in a card's own diff (e.g. a new ADR for a design decision), through an accepted Librarian proposal, or by hand.
- Changes to `.factory/`, `CLAUDE.md` or `AGENTS.md` raise a card to high risk, so they always pass a human.
- Every file stays short. The context pack includes only the parts relevant to the card (by file path and keyword), not the whole folder.

### Ad hoc memory: SQLite in the factory volume

| Data | Kept for | Used by |
| --- | --- | --- |
| Card threads (questions and answers) | Life of the card | Spec Checker, Planner on re-runs |
| Run records: role, backend, model, duration, cost estimate, exit status | 90 days | Metrics, Librarian |
| Run event streams (JSON lines, compressed) | 30 days | Debugging in the UI |
| Plan and review versions | Life of the card | Gate screens |
| Failure signatures: normalized CI error text, hashed | 180 days | Fixer early stop, Librarian |
| Per-card notes the Implementer leaves for the Fixer | Life of the card | Fixer |

Retention periods are settings. Use WAL mode; one writer goroutine.

### How the Librarian learns

1. Every CI failure is normalized (paths, line numbers and timestamps stripped) and hashed into a signature.
2. When a signature appears on 3 or more cards, or the Reviewer raises the same finding 3 or more times, the Librarian runs.
3. It drafts a change: a line in `gotchas.md`, a rule in `conventions.md`, a `CLAUDE.md`/`AGENTS.md` pointer, or a project skill override.
4. The proposal lands in Needs you with the evidence (the cards and logs behind it). Accepting it commits the change.

This follows OpenAI's Symphony experience: when agents miss, add guardrails and skills so they succeed next time, rather than patching the result by hand.

## Setup flows

### First run (once per machine)

1. `docker compose up -d`, then open `http://localhost:7777` (the port is a setting).
2. **Sign in to agents.** The Setup page opens a terminal in the container (xterm.js over a local WebSocket) and runs the vendor's own command: `claude` (then `/login`) or `claude setup-token`, and `codex login --device-auth`. The user completes sign-in in their browser. Credentials stay in the CLIs' own folders on named volumes. An API key in `.env` is the alternative. The same steps work from a shell: `docker compose exec factory claude`.
3. **Check.** The factory runs a tiny prompt on each backend, records the version and model list, and shows each as ready.
4. **Push access.** An SSH deploy key with write access to the repo, mounted into a volume readable only by the Git service's OS user. Plain git push uses it; v1 needs no GitHub token.

### Existing project

1. Pick a GitHub repo or a mounted local path. The factory clones it.
2. **Onboarding scan** (a Planner run, read-only): detects languages, package manager, test, lint, typecheck and build commands, how to start the app, and existing `CLAUDE.md`/`AGENTS.md` files.
3. The factory drafts `.factory/factory.yaml` and `.factory/memory/` (project, architecture, conventions) for the user to edit on one screen.
4. **Baseline check.** The factory runs CI on the default branch. If it is red, it creates a "Fix baseline" card at the top of Ready and dispatches nothing else until that card is Done. Without a green baseline, the Fixer cannot tell its failures from old ones.
5. The setup files are committed on the setup card's branch (`factory/<KEY>`) and pushed after the user approves (high tier, because they touch `.factory/`). Until that branch is merged, cards use the saved drafts as their `factory.yaml`.
6. If the scan finds repo hooks (`.claude/settings.json`) or MCP servers (`.mcp.json`), nothing is dispatched until the user confirms them, because `claude -p` runs them without a prompt.

### Greenfield project

1. Name the project and choose an empty GitHub repo or a new local folder.
2. **Idea chat.** The Ticket Writer interviews the user (goal, users, stack preferences, must-haves) and writes `.factory/memory/project.md` plus draft cards in To do.
3. One **initializer card** comes first and blocks the rest, following Anthropic's long-running harness pattern. It scaffolds the stack, adds a test runner and Playwright, writes `factory.yaml` commands, an `init.sh` and `CLAUDE.md`/`AGENTS.md`, and makes the first commit. It is high tier, so the user approves its plan and its push.
4. After the user merges it, the baseline is green by construction and the other cards can flow.

## Verification: CI, Fixer, preview and Playwright

Verification is the factory's sensor: automation can only be trusted as far as these checks reach. All steps here are fixed code, except the Fixer and Release agent steps.

### Local CI (Building)

- Runs the commands in `factory.yaml` in order: `setup`, `lint`, `typecheck`, `test`, `build`. Each has a timeout and is skipped if empty.
- Fast mode during Building: only tests related to changed files, when the project's runner supports it (for example `vitest related`, `jest --findRelatedTests`). Full suite in Verifying.
- Output is saved whole in SQLite. The Fixer gets a trimmed log: the failing step, the first errors, and the related stack traces, under a size limit.

### Fixer loop

1. CI fails → the failure signature is computed.
2. The Fixer makes one commit. CI runs again.
3. Stop when CI is green, after 3 tries, or when the same signature appears twice in a row (the Fixer is not making progress).
4. On stop without green, the card goes to Needs you with all tries attached.

### Verifying

1. Rebase the branch on the latest default branch. On conflict, the Implementer gets one try to resolve it; otherwise Needs you.
2. Full CI suite.
3. **Preview.** Start the app with `factory.yaml`'s `preview.start` command on a free port from a pool (default 4100–4199), and wait for `preview.ready_url` to answer. The board shows the link; the preview stays up while the card waits in Needs you.
4. **Playwright.** Run the Test Author's E2E tests (or the holdout set) against the preview, then a smoke suite (`preview.smoke`: pages load, no console errors, key routes return 200). The HTML report, traces and screenshots are saved and shown on the card.
5. **Release step.** Writes a changelog entry from the card and diff (Keep a Changelog format, under `Unreleased`) as part of the branch.
6. Push: low tier pushes its branch; medium and high go to Needs you for push approval. The user opens and merges the PR.

The image ships Playwright with Chromium only, to keep it small. Projects that need Firefox or WebKit can enable them in `factory.yaml`, which installs them in a cached volume.

### What needs extra care

- **Apps with a database or other services.** v1 supports a `services` command (for example a `docker compose` file the project already has) only if the user mounts the Docker socket, which gives the container control of the host's Docker. That is off by default and flagged in setup. Without it, projects must use in-memory or file-based stand-ins (SQLite, mocks).
- **Flaky tests.** A test that fails then passes on an unchanged rerun is marked flaky in SQLite and reported to the Librarian, not handed to the Fixer.

## Data model, API and config

### SQLite tables

| Table | Key columns |
| --- | --- |
| `projects` | id, name, repo\_url or source\_path, default\_branch, clone\_path, settings\_json |
| `cards` | id, project\_id, key (`FAC-42`), title, description, type, priority, column, risk\_tier, blocked\_by\_json, backend\_overrides\_json, created\_at, updated\_at |
| `acceptance_criteria` | id, card\_id, ac\_key (`AC-1`), given, when, then, locked |
| `card_events` | id, card\_id, from\_column, to\_column, actor (human, role, system), reason, at |
| `thread_messages` | id, card\_id, author (human or role), body, kind (question, answer, note), at |
| `runs` | id, card\_id, role, backend, model, attempt, status, exit\_code, started\_at, ended\_at, cost\_estimate\_usd, session\_id |
| `run_events` | run\_id, seq, type, payload (compressed JSON) |
| `artifacts` | id, card\_id, run\_id, kind (plan, review, ci\_log, playwright\_report, changelog, contract\_tests), path or blob, sha256 |
| `gates` | id, card\_id, kind, status (open, approved, rejected), decided\_by, decided\_at, note |
| `failure_signatures` | hash, project\_id, sample\_text, first\_seen, count |
| `memory_proposals` | id, project\_id, diff, evidence\_json, status |
| `backends` | name, version, signed\_in, rate\_limited\_until, last\_check |
| `secrets` | name, value (path of the push key only; never agent credentials) |
| `signature_hits`, `review_findings`, `flaky_tests` | Which cards hit each failure signature or reviewer finding, and flaky tests (Librarian evidence) |
| `card_notes` | Implementer notes for the Fixer (never shown to the Reviewer) |
| `idea_sessions` | Ticket Writer chats |

### HTTP API (served on loopback by default)

The full contract is `api/openapi.yaml`; the board's TypeScript client is generated from it and a Go test validates live responses against it. Main routes:


- `GET/POST /api/projects`, `GET/PATCH /api/projects/{id}`
- `GET/POST /api/projects/{id}/cards`, `GET/PATCH/DELETE /api/cards/{id}`
- `POST /api/cards/{id}/move` with `{to_column}`; the server checks the move is allowed
- `POST /api/cards/{id}/thread` (answer a question)
- `POST /api/gates/{id}/approve`, `POST /api/gates/{id}/reject`
- `GET /api/cards/{id}/runs`, `GET /api/runs/{id}/events` (paged)
- `GET /api/stream` (SSE): card moves, run events, backend status
- `POST /api/runs/{id}/cancel`
- `GET /api/backends`, `POST /api/backends/{name}/check`
- `POST /api/ideas` (Ticket Writer chat turn), `GET /api/ideas/{id}`
- `GET/PUT /api/projects/{id}/setup`, `POST /api/projects/{id}/baseline`, `PUT /api/projects/{id}/columns/{column}/mode`
- `GET /api/projects/{id}/metrics`, `GET/PATCH /api/settings`, `GET /api/terminal` (WebSocket sign-in terminal)

The API refuses requests whose Host is not loopback (DNS rebinding), cross-origin mutations, and non-JSON mutations (CSRF).

### `.factory/factory.yaml` (per project, in git)

```yaml
version: 1
commands:
  setup: pnpm install --frozen-lockfile
  lint: pnpm lint
  typecheck: pnpm tsc --noEmit
  test: pnpm vitest run
  test_related: pnpm vitest related --run {files}
  e2e: pnpm playwright test              # BASE_URL points at the card's preview
  build: pnpm build
preview:
  start: pnpm preview --port {port}
  ready_url: http://localhost:{port}/
  smoke: [/, /login]
roles:
  spec_checker: { backend: claude, tier: small }
  planner:      { backend: claude, tier: strong }
  implementer:  { backend: claude, tier: mid }
  fixer:        { backend: claude, tier: mid, max_tries: 3 }
  reviewer:     { backend: codex,  tier: strong, max_rounds: 2 }
  test_author:  { enabled: true, mode: visible }   # or holdout
  librarian:    { every_runs: 20 }
risk:
  high_paths: ["migrations/**", "src/auth/**", "src/payments/**"]
  medium_if: { files_over: 10, lines_over: 300 }
protected_paths: [".factory/**", ".github/**"]   # .factory/run/ is always exempt
hooks:
  after_create: pnpm install --frozen-lockfile    # 10 min timeout
  before_run: ""                                  # 60 s timeouts for the rest
  after_run: ""
  before_remove: ""
```

Factory-wide settings (ports, concurrency, tier-to-model mapping, retention) live in a separate file, `/data/settings.yaml` in the volume, not in the target repo.

## UI

The board is the home screen; everything else opens from a card. Built in React with Vite, TanStack Query, dnd-kit and a diff viewer component.

| Screen | What it shows | Main actions |
| --- | --- | --- |
| Board | A project switcher in the header (one instance holds several projects; the backend limits are shared across them), then the 8 columns; card chips show key, title, tier badge, backend icon, live run spinner, blocked badge. A header bar shows each backend's status and the count in Needs you | Drag cards, filter by tier or label, toggle a column's auto/manual mode |
| Card drawer | Tabs: Overview (description, AC), Thread, Plan, Diff, Runs (live log), CI, Review, Playwright report, Preview link | Edit card, answer questions, cancel a run, retry a stage |
| Needs you inbox | A queue of open gates, oldest first, each showing the evidence for that gate | Approve, reject with a note, hand a hint back |
| New idea | A chat panel with the Ticket Writer; draft cards appear beside it as they are written | Edit drafts, send to To do |
| Project setup | Onboarding scan results, editable `factory.yaml`, memory files, baseline CI result | Save, run baseline again |
| Agents | Backend versions, sign-in state, terminal for sign-in, concurrency limits, tier-to-model mapping | Open terminal, run check |
| Metrics | The numbers in the Metrics section, per week | — |

Design notes:

- Live updates come from one SSE stream; the board never polls.
- Run logs render the stream as readable steps (tool calls folded, text shown), not raw JSON.
- Keyboard: `n` new card, `j/k` move between cards, `a` approve in the inbox.
- Browser notifications (opt-in) when a card enters Needs you.

## Security

The container is the sandbox, and agents in Building can run shell commands. Anthropic's own dev container docs warn that a malicious project running without permission prompts could read anything in the container, including the Claude Code credentials. The factory limits that risk; it cannot remove it.

| Threat | Control |
| --- | --- |
| Agent reads or leaks CLI credentials | Agents run as the non-root `agent` user. Credentials live in that user's home volume; the factory never copies them into env vars or worktrees. Document: use the factory only with repos you trust. |
| Agent takes over the server through the repo | Every git, CI and preview command inside a project runs as `agent`, never as the server's user, so repo-controlled config and hooks cannot run with the server's rights. The server reads agent-written files only through a reader that refuses symlinks and paths outside the worktree. |
| Agent gets the push credential | The deploy key belongs to OS user `factory-git`, which only `factory gitd` runs as; agent processes run as another user and cannot read it (the Symphony spec gives the same advice for tracker credentials). Agents commit locally; only the factory pushes. |
| Agent edits its own guardrails | Protected paths (`.factory/**`, CI config, contract tests) fail the run if changed without a card that allows it. Factory skills are read-only in the image. |
| Prompt injection from card text, issue text or repo files | Card text is passed as data in the context pack, under a fixed heading. Read-only roles cannot write or run shell commands. Risk tiers catch sensitive diffs whatever the cause. |
| Network exfiltration | Optional egress firewall, modeled on the [reference dev container](https://code.claude.com/docs/en/devcontainer) `init-firewall.sh`. It needs the `NET_ADMIN` and `NET_RAW` capabilities, so it is opt-in. The allowlist covers the vendors' API domains, package registries and GitHub. |
| Repo hooks and MCP servers run without a prompt | `claude -p` without `--bare` runs the repo's `.claude/settings.json` hooks and `.mcp.json`. Setup lists any it finds and asks the user to confirm before the first run. |
| Board exposed on the network | The compose file publishes the port on `127.0.0.1` only. Exposing it on the network needs an explicit setting and a password. |
| Docker socket access | Off by default; enabling it (for service containers) shows a warning that it grants host-level Docker control. |

## Metrics

These tell you whether to give the factory more autonomy or less. The most important one is escape rate: failures found after merge.

| Metric | Definition | Why it matters |
| --- | --- | --- |
| Escape rate | Done cards later reverted or followed by a bug card linked to them, ÷ Done cards | Tests whether the gates are strong enough for auto-push |
| First-pass CI rate | Cards green on the Implementer's first CI run | Quality of plans and skills |
| Fixer use | Average tries per card; share that hit the limit | Shows Librarian targets |
| Review rejection rate | Review rounds that fail | Implementer quality, or a Reviewer that is too strict |
| Spec rejection rate | Cards the Spec Checker bounced | How well cards are written |
| Human wait time | Time cards spend in Needs you | Your own bottleneck |
| Lead time | To do → Done | Throughput |
| Usage | Runs and cost estimates per role and backend | Staying inside plan limits |

## Milestones

1. **M0 — Walking skeleton.** Docker image, board UI, SQLite, one project, Claude adapter, Implementer only. Exit: a card goes To do → Done on a sample repo with local CI.
2. **M1 — Core pipeline.** Spec Checker, Planner, Fixer, Reviewer, risk tiers, Needs you inbox, auto-push for low tier. Exit: 20 real cards on one repo; escape rate measured.
3. **M2 — Two vendors.** Codex adapter, cross-vendor review, backend status and rate-limit handling. Exit: adapter test suite passes on pinned versions of both CLIs.
4. **M3 — Verification.** Test Author, locked contract tests, holdout mode, preview pool, Playwright reports, Release step. Exit: a web app card shows a passing Playwright report and a working preview link.
5. **M4 — Setup and memory.** Greenfield flow with initializer card, existing-repo onboarding scan, baseline check, `.factory/memory/`, Librarian. Exit: both flows work on a fresh machine in under 15 minutes of user time.
6. **M5 — Public release.** Docs, security hardening (firewall option), sample repos, contribution guide.

## Open questions

- [ ] Confirm OpenAI's terms on unattended, parallel `codex exec` under a ChatGPT plan.
- [ ] Should the Test Author run on every card by default, or only on cards with UI or API acceptance criteria?
- [ ] Windows hosts: Docker Desktop with WSL2 is assumed; bind-mount performance for large repos needs testing.
- [x] Push credentials for remotes: an SSH deploy key held by `factory gitd` (M1). M0 pushes only to bind-mounted local repos.
- [ ] Later: when to add gh or the GitHub API (opening PRs, auto-merge for low risk).

## Sources

Pages opened while writing this spec, as of 12 Dec 2026.

- [Claude Code: Legal and compliance](https://code.claude.com/docs/en/legal-and-compliance)
- [Claude Code: Run Claude Code programmatically (headless)](https://code.claude.com/docs/en/headless)
- [Claude Code: Skills](https://code.claude.com/docs/en/skills)
- [Claude Code: Development containers](https://code.claude.com/docs/en/devcontainer)
- [Codex: Build skills](https://learn.chatgpt.com/docs/build-skills)
- [Codex: Authentication](https://learn.chatgpt.com/docs/auth)
- [Codex: CI/CD auth](https://developers.openai.com/codex/auth/ci-cd-auth)
- [Gemini CLI: Managing agent skills](https://geminicli.com/docs/cli/using-agent-skills/)
- [OpenAI: Symphony announcement](https://openai.com/index/open-source-codex-orchestration-symphony/) and [SPEC.md](https://github.com/openai/symphony/blob/main/SPEC.md)
- [Stripe: Minions, Part 2](https://stripe.dev/blog/minions-stripes-one-shot-end-to-end-coding-agents-part-2)
- [Anthropic: Harness design for long-running application development](https://anthropic.com/engineering/harness-design-long-running-apps)
- [Anthropic: Effective harnesses for long-running agents](https://www.anthropic.com/news/effective-harnesses-for-long-running-agents)
- [Simon Willison on StrongDM's software factory](https://simonwillison.net/2026/feb/7/software-factory/)
- [Mastra Factory beta announcement](https://mastra.ai/blog/announcing-mastra-factory-beta)
- [Vibe Kanban repository](https://github.com/BloopAI/vibe-kanban) and [shutdown post](https://vibekanban.com/blog/shutdown)
- [Addy Osmani: Software Factories, Light and Dark](https://addyosmani.com/blog/software-factories/)
- [Awesome Software Factories list](https://github.com/varun1505/awesome-software-factories)
- [Beads](https://github.com/steveyegge/beads)
- [Autonomee: Claude ToS explained](https://autonomee.ai/blog/claude-code-terms-of-service-explained/) (third-party summary of the October 2026 changes)
- [MintMCP: Stripe Minions explained](https://www.mintmcp.com/blog/stripe-minions-explained) (third-party; the 2-round CI cap comes from this summary's search snippet and is not confirmed in Stripe's own post)
