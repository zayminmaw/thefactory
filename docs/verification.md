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

1. Rebase the branch on the latest default branch. On conflict, the Implementer gets one try to resolve it; otherwise Needs you.
2. Full CI suite.
3. **Preview.** Start the app with `factory.yaml`'s `preview.start` command on a free port from a pool (default 4100–4199), and wait for `preview.ready_url` to answer. The board shows the link; the preview stays up while the card waits in Needs you.
4. **Playwright.** Run the Test Author's E2E tests (or the holdout set) against the preview, then a smoke suite (`preview.smoke`: pages load, no console errors, key routes return 200). The HTML report, traces and screenshots are saved and shown on the card.
5. **Release step.** Writes a changelog entry from the card and diff (Keep a Changelog format, under `Unreleased`) as part of the branch.
6. Push: low tier pushes its branch; medium and high go to Needs you for push approval. The user opens and merges the PR.

The image ships Playwright with Chromium only, to keep it small. Projects that need Firefox or WebKit can enable them in `factory.yaml`, which installs them in a cached volume.

## What needs extra care

- **Apps with a database or other services.** v1 supports a `services` command (for example a `docker compose` file the project already has) only if the user mounts the Docker socket, which gives the container control of the host's Docker. That is off by default and flagged in setup. Without it, projects must use in-memory or file-based stand-ins (SQLite, mocks).
- **Flaky tests.** A test that fails then passes on an unchanged rerun is marked flaky in SQLite and reported to the Librarian, not handed to the Fixer.
