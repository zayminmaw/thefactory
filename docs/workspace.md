# Worktrees, skills and CLI adapters

## The factory owns its own clone

The factory never works in the user's checkout. It keeps its own clone in a Docker volume and treats the user's repo as `origin`:

- **Repo with a remote (GitHub or any git host)**: git clone it, then git push each card branch to origin. The user opens and merges the PR on their host.
- **Local-only repo**: bind-mount it at `/mnt/source/<name>` (compose mounts `FACTORY_SOURCE`, default `./sources`, at `/mnt/source`), clone from that path, and push card branches (`factory/<card-id>`) back into it. Git refuses a push only to the branch checked out in a non-bare repo, and the factory never pushes to that branch. The user reviews and merges the card branch locally. The factory never pushes to the checkout's own remote unless the user connects the project to GitHub (Project setup › Remote, see [GitHub](github.md#connecting-a-project-to-github)). Until then the card's push note says so: it gives the `git push origin factory/<card-id>` command for opening a pull request, and tells the user to update main in the checkout after merging so the merge check sees it.

Why: git worktrees store absolute paths. Worktrees made inside the container but registered in the host checkout would point at paths that do not exist on the host. A private clone avoids that and keeps agents away from the user's uncommitted work.

## Per-card worktree

```
/data/projects/<project>/repo                    # factory clone (main worktree), skills linked too
/data/projects/<project>/worktrees/<card-id>/    # one per card, branch factory/<card-id>
    .claude/skills/factory-*  -> /opt/factory/factory-skills/*   (symlinks)
    .agents/skills/factory-*  -> /opt/factory/factory-skills/*   (symlinks)
    .factory/run/<run-id>/context.md, plan.md, review.json ...   (handoff files)
```

Lifecycle hooks, as in Symphony: `after_create` (install dependencies, e.g. `pnpm install`), `before_run`, `after_run`, `before_remove`. Each has a timeout (default 10 minutes for `after_create`, 60 seconds for the rest). Worktrees of Done cards are removed after 24 hours; branches are kept until a git fetch shows them merged.

## Skills injection

Your plan (link `factory-skills/` into `.claude/skills/`) works, with four additions:

1. **Link into two folders.** Claude Code reads `.claude/skills/`. Codex reads `.agents/skills/` from the working directory up to the repo root. Both follow symlinks ([Claude skills docs](https://code.claude.com/docs/en/skills), [Codex skills docs](https://learn.chatgpt.com/docs/build-skills)).
2. **Hide the links from git.** Add `.claude/skills/factory-*`, `.agents/skills/factory-*` and `.factory/run/` to the clone's `.git/info/exclude`. That file is shared by all worktrees, so it is written once per project. The user's `.gitignore` is never changed.
3. **Prefix every factory skill `factory-`.** This avoids name clashes with the repo's own skills, which still load alongside.
4. **Keep every factory skill out of the model's skill list.** Each `SKILL.md` sets `disable-model-invocation: true`. The factory starts a role with `/factory-<role>` in the prompt, which still works, and support skills are read by path. A listed description would be re-sent on every model call of every run, about 2.8k tokens for the role skills alone. A test checks the flag on every shipped skill; a project override in `.factory/skills/` should keep it.

The clone at `repo/` gets the same links on every sync, because the Spec Checker, the Answerer, onboarding and the ticket writer run there before a card has a worktree. Without them those roles ran without their skills.

Use **symlinks, not copies**. `/opt/factory/factory-skills` is part of the image and read-only, so an agent cannot edit the factory's skills. A project can override a factory skill by adding `.factory/skills/factory-<name>/`; the workspace manager links the override instead.

The CLI lists the skills it loaded when it starts. If the role's skill is missing from that list, the run fails with a message saying so, rather than going on with only the context pack.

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

The principles set `disable-model-invocation`, so agents never load them as skills. Each role skill lists the principles to read with the Read tool, either in the first turn or when a stated condition applies. The role's steps only sum them up. `guard-the-context-window` is linked but no role reads it, because roles have no subagents to hand bulk work to.

Each `SKILL.md` has `name` and `description` frontmatter, which both CLIs require or recommend. Claude-only fields (`allowed-tools`, `context: fork`) are ignored by Codex, so tool limits are set by the adapter's command line, not the skill.

## Adapter contract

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

- `claude -p "/factory-<role> ..." --output-format stream-json --verbose --model <alias> --permission-mode <mode> --allowedTools <list> --permission-prompts none --setting-sources project,local --tools <list>`
- Read-only roles: `--permission-mode dontAsk` with an allowlist of read tools plus WebSearch, which every role may use. Edit roles: `acceptEdits` plus `Bash(...)` rules for the project's commands, or `bypassPermissions` inside the container (the CLI refuses this as root, so the container runs as a non-root user).
- **Lean startup.** Every turn re-sends the system prompt, so whatever a run loads at startup is paid on every turn. The adapter keeps it to what roles use, without `--bare` (which needs an API key):
  - `--tools` lists only the built-in tools the role may call: Read, Glob, Grep, WebSearch, Skill and ToolSearch for all; Edit, Write and NotebookEdit for edit roles; Bash for edit+bash roles or when the role has Bash rules; WebFetch with `bypassPermissions`. A tool the model sees but may not call wastes prompt tokens and turns on denied calls. Skill keeps the repo's own skills usable; ToolSearch keeps repo MCP tools deferred.
  - `--setting-sources project,local` drops user-level plugins and hooks; the repo's settings still load. User-level sign-in settings (`apiKeyHelper`, an `env` block) are dropped too. `claude auth status` has no such flag and does load them, so Status reports `authMethod` `api_key_helper`, or `third_party` without a `CLAUDE_CODE_USE_*` variable in the runs' environment, as not signed in.
  - `ENABLE_CLAUDEAI_MCP_SERVERS=false`, `CLAUDE_CODE_DISABLE_BUNDLED_SKILLS=1` and `CLAUDE_CODE_DISABLE_AUTO_MEMORY=1` drop the account's claude.ai connectors, the bundled skills and auto memory. Auto memory would also carry notes from one role to the next, which Reviewer independence forbids.
  - Measured on Claude Code 2.1.346 (first-turn prompt): read-only roles 24.3k → 9.5k tokens, edit roles 22.7k → 11.7k.
- Without `--bare`, `claude -p` runs the repo's `.claude/settings.json` hooks and `.mcp.json` servers with no trust prompt. That is acceptable for the user's own repos and is called out in setup.
- Parse `system/init` (to confirm skills and model loaded, and the session id), `system/api_retry` and `rate_limit_event` (rate limits) and the final `result` (cost, token usage, session id; a usage-limit message here also counts as a rate limit). Each assistant message's usage gives that turn's prompt size, stored on the turn's first event; the run keeps its token totals and its largest prompt. A run that ends without a `result` (turn limit, cancel, crash) stores the sum of its messages' usage instead. Its prompt counts are exact, but output tokens are a lower bound: each streamed message carries only an early output count, and the final count arrives only in the `result` (measured on Claude Code 2.1.346: input and cache counts matched the result exactly, output summed to 33 against 163). Exit code 0 means success.
- A run stopped by a usage limit gets run status `rate_limited`. The next run of the same role on the card passes `--resume <session id>` (Codex: `codex exec resume <id>`) with a prompt that says it continues. A resume that fails before the first turn falls back to a fresh session.

**Codex adapter**: `codex exec --json` in the worktree, with sandbox and approval settings per tool policy. Exact flags are pinned against the Codex version in the image and covered by adapter tests.

**Version pinning**: both CLIs are installed at fixed versions in the image, with auto-update off (`DISABLE_AUTOUPDATER=1` for Claude Code). Upgrades ship as new factory releases after the adapter tests pass. Vibe Kanban follows the same practice.

## Adding a project

Opening a project works like opening a folder in an editor. `GET /api/sources` lists the git repos in the source root (`-sources`, default `/mnt/source`) and one level below it, skipping hidden folders. It reads `.git` files directly rather than running git, because the repos belong to the host user. For each repo it suggests a project name (the folder name, lower-cased), a default branch (`main`, then `master`, then the checked-out branch, since the user may have a feature branch checked out), a card key prefix, and whether it is empty or already a project. A repo counts as empty only when the factory can read it and finds no refs at all: no loose refs, no packed refs and no reftable. An unreadable HEAD, a reftable repo, or a branch with no commits while other branches have history is never empty. A worktree or submodule whose git directory lies outside the mount is not listed.

`POST /api/projects` needs only `source_path` or `repo_url`. The server fills a blank name, branch and key prefix the same way, and a source repo that is empty by that rule starts greenfield. A source whose git HEAD can't be read, or a worktree whose git directory is not mounted, is refused with the reason. The New project dialog shows the repo list first; cloning from a URL is the secondary path.

`factory add [dir]` does the same from a terminal on the host. The server sees the repo under its own path, so the command matches it by folder name and HEAD commit through `/api/sources`, then creates the project and opens its board. `--url` clones from the repo's `origin` remote instead. It talks to `FACTORY_URL` (default `http://127.0.0.1:7777`) and sends `FACTORY_PASSWORD` when the board has one.
