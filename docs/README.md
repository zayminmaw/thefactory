# thefactory design docs

The design of thefactory, split by topic. These docs are the source of truth: when a decision changes, update the doc that covers it in the same change.

| Doc | Covers |
| --- | --- |
| [Overview](overview.md) | Summary, goals, non-goals, decisions already made |
| [Prior art](prior-art.md) | How others build software factories |
| [Compliance](compliance.md) | Subscription terms for Claude Code and Codex, project license |
| [Architecture](architecture.md) | Stack, components, concurrency defaults |
| [Board](board.md) | Columns, card lifecycle, card fields, scheduler rules |
| [Roles](roles.md) | Agent roles, rules that keep them honest, model mapping |
| [Risk and gates](risk-and-gates.md) | Risk tiers and the gates in Needs you |
| [Workspace](workspace.md) | Adding a project (repo picker, `factory add`), the factory's clone, worktrees, skills injection, adapter contract |
| [Memory](memory.md) | Persistent memory in the repo, run data in SQLite, the Librarian |
| [Setup](setup.md) | First run, existing projects, greenfield projects |
| [GitHub](github.md) | Token, pull requests, auto-merge for low tier, keeping pushed branches current, pull request feedback, dark factory mode |
| [Verification](verification.md) | Local CI, Fixer loop, preview and Playwright |
| [Data model](data-model.md) | SQLite tables, HTTP API, `factory.yaml` |
| [UI](ui.md) | The board's pages and how they fit together |
| [Security](security.md) | Users, sandbox, network |
| [Metrics](metrics.md) | What the factory measures; the Reviewer eval and card suite that measure the factory itself |
| [Roadmap](roadmap.md) | Milestones and open questions |
| [Sources](sources.md) | Pages consulted while writing the design |
