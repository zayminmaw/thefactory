# Agent roles

Each role is a **blueprint**: fixed steps around one agent step. Each agent step is a fresh CLI session (one exception: a run stopped by a usage limit is resumed by the same role, see board.md) started with a role skill (`/factory-<role>`), a context pack file, and a tool allowlist. No role can see another role's transcript; roles share only files.

## Core pipeline

| # | Role | Input (context pack) | Output | Tools allowed | Model tier | Fixed steps around it |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | Spec Checker | Card text, AC, repo summary, the unfinished cards it waits on | `spec.json`: pass, or a list of questions | Read-only | Small | Before: lint the card (has AC, has type). After: post questions to the thread and move the card to Needs you |
| 2 | Planner | Card, AC, repo, `.factory/memory/` | `plan.md` (steps, files touched, test plan, risk tier with reasons) | Read-only + write `plan.md` | Strong | After: compute the rule-based tier; final tier = max(planner, rules); add unfinished cards whose plans touch the same files to `blocked_by` |
| 3 | Implementer | Card, AC, `plan.md`, contract tests | Commits on `factory/<card-id>` | Edit, Bash in worktree | Mid | Before: create worktree, run setup hook. After: check protected paths, run local CI |
| 4 | Fixer | CI failure log (trimmed), diff, `plan.md` | One fix commit per try | Edit, Bash in worktree | Mid | Loop: run CI → Fixer → CI, max 3 tries. Stop early if the same failure signature repeats twice |
| 5 | Reviewer | Card, AC, `plan.md`, diff vs base, CI summary, the factory's test-gaming checks when any fired. **Not** the implementer's transcript or notes | `review.json`: pass/fail, findings with file, line, severity, AC id | Read-only + run tests | Strong, ideally the other vendor | After: fail → findings go back to the Implementer, max 2 rounds |

Every role may also use WebSearch, for current versions and docs.

## Optional roles

| # | Role | When it runs | Output |
| --- | --- | --- | --- |
| 6 | Ticket Writer | From the "New idea" chat panel | Draft cards in To do, each with AC. Never moves them to Ready. On a greenfield project, the stack for the initializer card (the server writes it in) |
| 7 | Test Author | After Planning, before Building, when the card or project turns it on | Playwright E2E tests mapped to AC ids, committed first. They must fail before code exists (a quick run checks this) |
| 8 | Librarian | Every N completed runs (default 20) or on demand | A proposal card in Needs you with a diff to `CLAUDE.md`, `AGENTS.md`, `.factory/memory/` or a skill override |
| 9 | Release | In Verifying, after checks pass | A changelog entry, a running local preview and a smoke-check result |
| 10 | Answerer | Dark factory mode only, when the Spec Checker, Test Author, Implementer or Fixer has questions | Answers from the card, thread, plan, memory and code (read-only, strong tier), or hands the questions to the human. At most three runs per card ([GitHub](github.md#dark-factory-mode)) |

## Rules that keep roles honest

- **Reviewer independence.** A new session with only the files listed above. The default sets the Reviewer to the other backend (Codex reviews Claude's code and vice versa) when both are signed in. The user can turn a backend off on the Agents page (`disabled_backends` in `/data/settings.yaml`). No new run starts on a backend that is off, and any role set to it, including by a card override, falls back to an enabled, signed-in backend, the same as when it is signed out. Runs already going finish. A job waiting for a slot moves to the fallback backend. When a later role in a running stage moves to the fallback, it first waits for a free slot there, so the per-backend limit holds. The old backend's slot stays held until the stage ends. With every backend off, cards wait in their column.
- **Locked contract tests.** After the Test Author commits, the factory records the hash of each test file. If the Implementer or Fixer changes one, the run fails. Only the human can unlock a test. Planning always writes this contract-test record, including when the Test Author is skipped or runs in holdout mode. If the record is missing or unreadable, the card stops in Needs you instead of building without the lock.
- **Optional holdout mode.** As at StrongDM, E2E tests can stay outside the worktree and run only in Verifying, so the Implementer cannot write code that targets them.
- **No questions mid-run.** Agent steps run non-interactively. Claude runs with `--permission-prompts none`, which removes `AskUserQuestion`. A role that needs input writes `questions.json`; the factory posts it to the card thread and moves the card to Needs you.
- **Structured outputs.** Spec Checker, Planner and Reviewer return JSON. Claude Code supports `--json-schema` with `--output-format json`; Codex supports `codex exec --output-schema <file>`. Invalid JSON counts as a failed run.
- **Budgets.** Each role has a turn limit (counted by the adapter from the event stream) and, for API-key users, a `--max-budget-usd` cap. `--output-format json` reports `total_cost_usd` (a client-side estimate) and token usage, both stored per run: prompt tokens split into new input, cache writes and cache reads, output tokens, and the largest single-turn prompt. The card's Runs tab (one row per session) and the Metrics page show them.
- **Few turns.** Every turn re-sends the whole session, so cost grows with turns times context. Role skills batch independent reads and searches into one turn, read the context pack once and never read other roles' skills. The Planner records what it checked under `Verified facts` in the plan, and the Implementer uses those facts instead of checking them again. None of this narrows what a role checks.
- **Small packs.** The diff in the Reviewer, Fixer and Release packs (60, 20 and 15 KB) shows lockfiles only as line counts. When the rest is still too long, every file is cut to the same size with a note, so no changed file drops out (a cut from one end once left a Reviewer only lockfile hashes, and it re-read 34 files). Factory skills stay out of the model's skill list (workspace.md › Skills injection).

## Model mapping

Roles name a tier (`small`, `mid`, `strong`), not a model. `/data/settings.yaml` maps each backend's tiers to a model and a reasoning effort (`models` and `efforts`, edited on the Agents page), so users can change them without code changes. Example defaults: Claude `small = haiku`, `mid = sonnet`, `strong = opus`; Codex tiers set from its own model list at setup. A blank model or effort uses the CLI's default.

Effort reaches the CLI as `claude --effort <level>` (low, medium, high, xhigh, max) or `codex exec -c model_reasoning_effort="<level>"` (minimal, low, medium, high, xhigh; a model may support only some). A role can override its tier's effort in `factory.yaml` (`roles.planner.effort: max`). The server rejects a value the backend does not accept, in `factory.yaml`, in `settings.yaml` at startup and on save; the settings API returns the accepted values (`effort_levels`) so the board does not keep its own copy; if a card's backend override moves a role to a backend that does not accept its effort, the tier's effort applies instead.
