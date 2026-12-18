# Roadmap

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
- [x] The GitHub API for pull requests: the factory opens them, auto-merges low tier when the project opts in, and merges every tier in dark factory mode ([GitHub](github.md)). Still no `gh`.
