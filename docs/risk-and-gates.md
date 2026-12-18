# Risk tiers and human gates

The tier decides how much the human sees. Final tier = the higher of the Planner's tier and the rule-based tier. Rules can raise a tier; nothing an agent says can lower it. The rule check runs twice: once on the plan, and again on the real diff in Review.

| Tier | Typical work | Plan approval | Push |
| --- | --- | --- | --- |
| Low | Copy, styles, small isolated fixes, tests only | No | Automatic when CI, Review and Verifying all pass. The factory merges the PR too when the project turns on auto-merge |
| Medium | New feature inside existing modules, a few files | No | Gatekeeper approves in Needs you |
| High | Auth, payments, data migrations, public APIs, dependencies, infra | Yes, before Building | Gatekeeper approves in Needs you |

## Rule-based tier (defaults, editable in `factory.yaml`)

- **High** if the diff touches: migration folders, auth or payment paths, `Dockerfile`, CI config, `.env*` templates, dependency manifests or lockfiles, `.factory/` (except the handoff folder `.factory/run/`), `CLAUDE.md`, `AGENTS.md`, or any path listed under `risk.high_paths`.
- **At least medium** if the diff changes more than 10 files or 300 lines, adds a new top-level module, or deletes any test.
- **Low** otherwise, if the Planner also said low.

Deterministic checks fail closed. If an input to the rules or guards cannot be read, the card stops in Needs you with the error and no gate passes on missing data. Such inputs include the diff stats, the base branch's top-level entries, the contract-test record, a commit of the agent's work and the holdout test copy. A test run that cannot complete (setup fails, the preview does not start, a timeout) never counts as "the contract tests fail before implementation".

## Test-gaming checks

Agents sometimes make checks pass instead of making the code right: a skipped test, a removed or loosened assertion, a suppressed type or lint error, an empty error handler, a Fixer try that changes only tests. One study of 327 agent pull requests found such a cheat in about 2% (strict count) to 8% (loose count) of them ([write-up](https://dev.to/moonrunnerkc/ai-agents-cheat-on-pull-requests-i-mined-327-of-them-to-prove-it-43ij)). Fixed code (`internal/risk/gaming.go`) looks for these patterns in the lines the diff adds and removes, in Review, and checks each Fixer try when the factory commits it, in Building or Verifying:

| Signal | Strength |
| --- | --- |
| Assertions removed from an existing test file (more removed than added) | Strong |
| A test skipped or narrowed (`.skip(`, `.only(`, `xit(`, `t.Skip(`, `@pytest.mark.skip`, `@Disabled`, `#[ignore]`, ...) | Strong |
| A type or lint check suppressed (`@ts-ignore`, `eslint-disable`, `//nolint`, `# type: ignore`, `# noqa`, `@SuppressWarnings`, ...) | Strong |
| A Fixer commit that changes only test files | Strong |
| Exact assertions replaced by looser ones (`toEqual` to `toBeTruthy`, `assert.Equal` to `assert.True`) | Hint |
| An empty error handler (`catch {}`, `except: pass`, `if err != nil {}`) | Hint |

A line that only moved (the same pattern removed elsewhere in the file) does not count. The checks are noisy (the same study measured 40 to 50% precision for similar detectors), so they never block. `factory.yaml` `risk.gaming` sets what they do: `raise` (default) raises the tier to at least medium for a strong signal, with the signal as the reason, so a human sees the push; `hint` and `raise` both post every signal on the card thread and list the diff's signals for the Reviewer under "Diff checks (may be false alarms)" (in `raise`, flagged Fixer tries too); `off` turns them off.

## Gates in Needs you

| Gate | Raised by | Human actions |
| --- | --- | --- |
| Spec questions | Spec Checker | Answer in the note and re-check (the note goes to the thread), re-check and allow protected paths for the card, or send it back to To do for edits |
| Plan approval | High tier | Approve, edit `plan.md` and approve, or reject with a comment (re-plans) |
| Push approval | Medium and high tier | Push, request changes (back to Building with the comment), or close |
| Fixer exhausted | Building | Give a hint and retry, take over by hand, or close |
| Review rounds exhausted | Review | Overrule the Reviewer, add a hint, or close |
| Memory proposal | Librarian | Accept (opens a PR or commits), edit, or reject |
| PR feedback | The merge check, on new reviews or comments on a factory PR (when the project does not rework automatically) | Send to the factory (back to Building with the feedback and a note), or ignore |
| Merge blocked | The merge watcher, for an auto-merge PR | Try the merge again, or take the merge over (auto-merge off for the card) |

Every gate shows the evidence on one screen: the card, the plan, the diff, CI output, review findings, the Playwright report and the preview link. Nothing reaches the default branch except through a PR. The user merges it, so their own review is the final gate, except for low-tier PRs in a project with auto-merge on, and for every PR in dark factory mode, which also skips plan and push approval and sends most agent questions to the Answerer ([GitHub](github.md#dark-factory-mode)).
