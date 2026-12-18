# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Session Bootstrap

At the start of every session, before doing anything else:

1. Run `token-saver:start` — enable token efficiency rules

## How I want you to work (read this first)

These three rules override the instinct to be fast or to look productive. In this codebase,
a wrong assumption is more expensive than a clarifying question.

1. **Ask when unclear or unsure.** If a request is ambiguous, if there are two reasonable
   interpretations, or if you'd be guessing at intent, file structure, or an API contract —
   stop and ask. A short question now beats a large wrong diff. Do **not** invent file paths,
   component names, env vars, or endpoints to fill a gap; ask instead.

2. **Think before you code.** Before writing or editing, state your plan: what files you'll
   touch, what you expect to find, and why. For non-trivial changes, outline the approach and
   wait for confirmation rather than producing a large diff immediately.

3. **Verify before you assume.** Read the actual file before editing it. Confirm a function,
   prop, hook, or export exists before calling it. Check which library/version is in use
   (this repo has several overlapping ones — see Gotchas). Don't assume a pattern from one
   part of the app applies everywhere; grep and confirm.

If a task conflicts with these rules, surface the conflict instead of silently resolving it.

## Commands

- Go tests: `make test` (or `go test ./...`); with the race detector: `make test-race`
- Single test: `go test ./internal/engine -run TestFixerLoopAndMediumPushGate -v`
- Lint: `make lint` (go vet + gofmt)
- Live adapter tests against the real signed-in CLIs (uses plan quota; only when asked): `make test-live`
- Measuring the factory (real claude CLI, uses plan quota; only when asked): `make eval-reviewer` (Reviewer vs planted bugs), `make bench` (fixed card suite). Scripted, no tokens: `EVAL_ALL=1 go test ./internal/engine -run TestReviewerEvalHarness`, `BENCH_FAKE=1 scripts/bench.sh`
- Board: `make web` (build), `make web-test` (typecheck + vitest), `make gen` (regenerate the TS client from `api/openapi.yaml`)
- Run on the host with scripted fake agents: `make dev-fake` → http://127.0.0.1:7777
- Image: `make docker`; full stack: `docker compose up -d --build`

The design docs in `docs/` (index: `docs/README.md`) are the source of truth. When a decision changes, update the doc that covers it in the same change.

## Layout

`cmd/factory` (binary: `serve`, `gitd`) · `internal/engine` (scheduler, blueprints, gates) · `internal/backend` (Claude/Codex adapters + fake) · `internal/api` (HTTP, SSE, terminal; contract-tested against `api/openapi.yaml`) · `internal/{store,board,ci,risk,memory,workspace,gitd,sandbox,preview}` · `web/` (React board) · `factory-skills/` (role skills) · `deploy/` (Dockerfile, entrypoint, firewall) · `examples/hello-web` (sample project).

## What thefactory is

A self-hosted, single-user Docker app (Apache-2.0). It turns kanban cards into reviewed, tested git branches by running the user's own `claude` and `codex` CLIs through fixed roles and gates. The human is Product Owner (writes and accepts cards) and Gatekeeper (answers questions, approves risky plans and pushes). With a GitHub token the factory opens the PR; the user merges it unless the project turns on auto-merge (low tier) or dark factory mode (docs/github.md).

## Stack (docs/architecture.md)

- **Backend:** Go, `chi` for HTTP, `modernc.org/sqlite` (pure Go, no cgo; WAL mode, one writer goroutine), SSE (or `coder/websocket`) for live updates.
- **Frontend:** React with Vite, Tailwind CSS, TanStack Query and dnd-kit. The TypeScript client is generated from an OpenAPI spec, so do not hand-write shared types.
- **Packaging:** one image holding the Go server, the React board, pinned `claude` and `codex` CLIs (auto-update off, `DISABLE_AUTOUPDATER=1`), and Playwright with Chromium only. The container runs as a non-root user.

## Core invariants

These rules shape most of the design. Do not break them without changing the docs first.

- **Deterministic code owns the pipeline; agents fill only the steps that need judgment.** The Go server, never an agent, creates worktrees, runs CI, computes risk tiers, pushes branches and moves cards.
- **Never touch vendor credentials.** Spawn the unmodified `claude` CLI, not the Agent SDK, for subscription users. Never read, copy or log `~/.claude`, `CLAUDE_CODE_OAUTH_TOKEN` or `~/.codex/auth.json`. Check login state only by running the CLI. Use `--bare` only with an API key.
- **git CLI for git; GitHub API only for pull requests.** No `gh`. `factory gitd` alone holds the push credentials (the GitHub token, or an SSH key) as a separate OS user, so agents cannot read them, and it makes the only GitHub API calls: open, read and merge PRs whose head is `factory/*` (docs/github.md).
- **The factory works in its own clone** at `/data/projects/<project>/repo`, never in the user's checkout. Each card gets the worktree `worktrees/<card-id>` on the branch `factory/<card-id>`.
- **Roles are blueprints:** fixed steps around one agent step. Each agent step is a fresh non-interactive CLI session, except that a run stopped by a usage limit is resumed by the same role. Roles share only handoff files under `.factory/run/<run-id>/`, never transcripts. The Reviewer must not see the Implementer's transcript or notes.
- **Risk tier = max(Planner's tier, rule-based tier).** Rules can raise a tier, and nothing an agent says can lower it. The rules run on the plan and again on the real diff.
- **Factory skills** live in `factory-skills/factory-<role>/SKILL.md`. They are read-only in the image and symlinked, never copied, into both `.claude/skills/` and `.agents/skills/` in each worktree. They are hidden from git through `.git/info/exclude`, never through the user's `.gitignore`. Every skill name starts with `factory-`.
- **Two stores:** knowledge that should outlive the factory goes in the target repo's `.factory/memory/` and reaches git only through a reviewed commit. Run data (cards, runs, events, failure signatures) goes in SQLite in the factory volume.
- **Two config files:** per-project config is `.factory/factory.yaml` in the target repo. Factory-wide settings (concurrency, ports, tier-to-model mapping, retention) are in `/data/settings.yaml`.

## Key components (docs/architecture.md › Components)

Board API, Scheduler, Blueprint runner, Agent adapters (shared `Backend` interface: `Status`, `Run`, `Cancel`), Workspace manager, CI runner, Preview manager (port pool 4100–4199), Memory service and Git service. Cancelling a run sends SIGINT, then SIGTERM after a grace period.

## Build order

Follow the milestones in docs/roadmap.md: M0 walking skeleton (Claude adapter and Implementer only) → M1 core pipeline → M2 Codex adapter → M3 verification → M4 setup and memory → M5 release. Each milestone has an exit criterion in that doc.
