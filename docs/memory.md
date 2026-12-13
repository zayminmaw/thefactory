# Memory layer

The line between the two stores: **knowledge that should outlive the factory goes in git; what happened during runs goes in SQLite.** Agents never write memory directly. The factory assembles what each run reads, and memory changes reach git only through a reviewed commit.

## Persistent memory: files in the target repo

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

## Ad hoc memory: SQLite in the factory volume

| Data | Kept for | Used by |
| --- | --- | --- |
| Card threads (questions and answers) | Life of the card | Spec Checker, Planner on re-runs |
| Run records: role, backend, model, duration, cost estimate, exit status | 90 days | Metrics, Librarian |
| Run event streams (JSON lines, compressed) | 30 days | Debugging in the UI |
| Plan and review versions | Life of the card | Gate screens |
| Failure signatures: normalized CI error text, hashed | 180 days | Fixer early stop, Librarian |
| Per-card notes the Implementer leaves for the Fixer | Life of the card | Fixer |

Retention periods are settings. Use WAL mode; one writer goroutine.

## How the Librarian learns

1. Every CI failure is normalized (paths, line numbers and timestamps stripped) and hashed into a signature.
2. When a signature appears on 3 or more cards, or the Reviewer raises the same finding 3 or more times, the Librarian runs.
3. It drafts a change: a line in `gotchas.md`, a rule in `conventions.md`, a `CLAUDE.md`/`AGENTS.md` pointer, or a project skill override.
4. The proposal lands in Needs you with the evidence (the cards and logs behind it). Accepting it commits the change.

This follows OpenAI's Symphony experience: when agents miss, add guardrails and skills so they succeed next time, rather than patching the result by hand.
