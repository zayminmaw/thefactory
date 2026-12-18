# Verification: CI, Fixer, preview and Playwright

Verification is the factory's sensor: automation can only be trusted as far as these checks reach. All steps here are fixed code, except the Fixer and Release agent steps.

## Local CI (Building)

- Runs the commands in `factory.yaml` in order: `setup`, `lint`, `typecheck`, `test`, `build`. Each has a timeout and is skipped if empty.
- Fast mode during Building: only tests related to changed files, when the project's runner supports it (for example `vitest related`, `jest --findRelatedTests`). Full suite in Verifying.
- Output is saved whole in SQLite. The Fixer gets a trimmed log: the failing step, the first errors, and the related stack traces, under a size limit.

## Fixer loop

1. CI fails → the failure signature is computed.
2. The Fixer makes one commit. CI runs again.
3. Stop when CI is green, after 3 tries, or when the same signature appears twice in a row (the Fixer is not making progress).
4. On stop without green, the card goes to Needs you with all tries attached.

## Verifying

1. Rebase the branch on the latest default branch. A conflict only in `CHANGELOG.md` is settled by fixed code, keeping the default branch's version: every card adds an entry there, so two cards in flight conflict on it once one merges, and step 5 writes this card's entry again. On any other conflict the Implementer gets one try to resolve it; otherwise Needs you. Resolved conflicts are new code nobody reviewed, so the card then goes back to Review, and Verifying starts again after it.
2. Full CI suite.
3. **Preview.** Start the app's services (`run.services`, or else `preview.start`; see [data-model.md](data-model.md#factoryfactoryyaml-per-project-in-git)) on free ports from a pool (default 4100–4199), each after the one before is ready. The board shows the link; the preview stays up while the card waits in Needs you.
4. **Playwright.** Run the Test Author's E2E tests (or the holdout set) against the preview, then a smoke suite (`preview.smoke`: pages load, no console errors, key routes return 200). The HTML report, traces and screenshots are saved and shown on the card.
5. **Release step.** Writes a changelog entry from the card and diff (Keep a Changelog format, under `Unreleased`) as part of the branch.
6. Push: low tier pushes its branch; medium and high go to Needs you for push approval (dark factory mode skips it). With a GitHub token the factory opens the PR, and merges it when auto-merge applies; otherwise the user opens and merges it ([GitHub](github.md)).

The image ships Playwright with Chromium only, to keep it small. Projects that need Firefox or WebKit can enable them in `factory.yaml`, which installs them in a cached volume.

## Run kit (the board's Run page)

The user can run the app by hand from the Run page and watch every service's log. It starts the same services as card checks, so what the user tries is what Playwright tested.

- **What runs:** the default branch or any card that has a worktree. The default branch runs in its own detached worktree, `worktrees/_run`, reset to `origin/<default>` after a fetch on each start, never in the clone's checkout that card worktrees branch from. Untracked files (installed dependencies) are kept between runs. It runs `commands.setup` (or else `hooks.after_create`) first, streamed to the `setup` log, with a 10-minute limit. A card's worktree runs as it is, with no setup, since its CI already installed dependencies and a second install could race a running stage.
- **One run per project.** Starting again (or Restart) stops the run before. Stop sends SIGINT, then SIGTERM, to each service, the last started first. Logs stay readable until the next start.
- **Logs:** each service keeps its last 5000 lines (a carriage return overwrites the line, as in a terminal). New lines reach the board in batches every 250 ms on the SSE stream; a client that misses lines refetches the log. The board renders ANSI colours as text styles and never as HTML.
- **Lifecycle:** removing the project, deleting the card or cleaning up its worktree stops a run on it. Shutting the factory down stops every run. A run is not project work, so it never blocks removing a project; only its start (fetch, setup, waiting for services to be ready) is.
- Everything runs as `agent`, like card checks, on ports the compose file already publishes on loopback.

## What needs extra care

- **Apps with a database or other services.** v1 supports a `services` command (for example a `docker compose` file the project already has) only if the user mounts the Docker socket, which gives the container control of the host's Docker. That is off by default and flagged in setup. Without it, projects must use in-memory or file-based stand-ins (SQLite, mocks).
- **Flaky tests.** A test that fails then passes on an unchanged rerun is marked flaky in SQLite and reported to the Librarian, not handed to the Fixer.
