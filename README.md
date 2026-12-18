<div align="center">

# thefactory

**A self-hosted kanban board that turns cards into reviewed, tested git branches.**

You write the card. Your own Claude Code and Codex CLIs plan, test, build and review it through fixed roles and gates.
You approve what's risky, and you open and merge the pull request.

[![CI](https://github.com/zayminmaw/thefactory/actions/workflows/ci.yml/badge.svg)](https://github.com/zayminmaw/thefactory/actions/workflows/ci.yml)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)
![Go](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)
![React](https://img.shields.io/badge/React-board-61DAFB?logo=react&logoColor=black)
![Docker](https://img.shields.io/badge/runs%20in-Docker-2496ED?logo=docker&logoColor=white)

[Get started](#your-first-project-in-10-minutes) · [How it works](#how-it-works) · [Risk and gates](#risk-and-gates) · [Security](#security-model) · [Design docs](docs/README.md)

<br>

<img src="docs/images/board.png" alt="The thefactory board: cards moving from To do through Building to Done, with a Needs you column for push approvals and spec questions" width="100%">

</div>

## Why thefactory

- **Uses the subscriptions you already have.** It runs your signed-in `claude` and `codex` CLIs, unmodified. No new API bill unless you choose to use a key.
- **Code owns the pipeline; agents fill only the steps that need judgment.** The server, never an agent, creates worktrees, runs CI, computes risk, pushes branches and moves cards.
- **Reviewed by a fresh pair of eyes.** Each role is a new, non-interactive CLI session with one role skill. The Reviewer never sees the Implementer's transcript.
- **Risk can only go up.** A rule-based risk tier is checked against the plan and the real diff, and nothing an agent says can lower it.
- **You stay in charge of `main`.** The factory works in its own clone and pushes only `factory/*` branches. You open and merge the PR.
- **Self-hosted and single-user.** One Docker container on your machine, with the board on `localhost`.

## How it works

```
To do → Ready → Planning → Building → Review → Verifying → Done
                     ↘ Needs you: questions, plan and push approvals, escalations ↙
```

| Stage | Who | What happens |
| --- | --- | --- |
| **Ready** | Spec Checker | Checks the card has clear acceptance criteria, or asks you questions |
| **Planning** | Planner (+ optional Test Author) | Writes `plan.md` with steps, files and a risk tier; the Test Author can write failing Playwright tests first |
| **Building** | Implementer, then Fixer | Commits on `factory/<card>` in its own worktree; the server runs your CI and the Fixer retries failures |
| **Review** | Reviewer | Reads the diff against the plan and acceptance criteria, ideally with the other vendor's model |
| **Verifying** | Server + Release | Starts a preview, runs Playwright and a smoke check, then pushes or asks you to approve |

Everything that waits on you lands in **Needs you**, with the evidence on one screen: the plan, the diff, CI output, review findings, the Playwright report and the preview link.

<table>
  <tr>
    <td width="50%"><img src="docs/images/needs-you.png" alt="Needs you inbox showing a push approval with the card, acceptance criteria and plan"></td>
    <td width="50%"><img src="docs/images/card.png" alt="Card drawer with the pipeline stepper, acceptance criteria and branch details"></td>
  </tr>
  <tr>
    <td align="center"><b>Needs you:</b> approve a push or answer a question, with the evidence beside it</td>
    <td align="center"><b>Card drawer:</b> pipeline, plan, diff, checks and live run logs for each card</td>
  </tr>
</table>

## Your first project in 10 minutes

### What you need

- **Docker** (Docker Desktop on macOS and Windows).
- **A Claude Code or Codex subscription**, or an `ANTHROPIC_API_KEY` / `OPENAI_API_KEY`. One backend is enough to start.

### 1. Start the factory

```sh
git clone https://github.com/zayminmaw/thefactory.git
cd thefactory
docker compose up -d --build
open http://localhost:7777
```

### 2. Sign in to your agents

Open **Agents and settings**. Each agent card shows the vendor's own sign-in command. Run it in your terminal:

```sh
docker compose exec -u agent factory claude auth login     # Claude Code
docker compose exec -u agent factory codex login --device-auth   # Codex
```

Finish sign-in in your browser, then press **Check**. The card turns ready.

> [!NOTE]
> thefactory never reads, stores or relays your credentials. The CLIs keep them in their own folders on the `agent-home` volume. For Codex device login, first turn on device-code sign-in in your ChatGPT security settings. If you'd rather pay per use, put an API key in `.env`.

### 3. Add the sample project

The repo ships a tiny web app to practise on:

```sh
examples/setup-sample.sh     # creates ./sources/hello-web as a git repo
```

On the board, choose **New project** and pick **hello-web**. The sample already has a `.factory/factory.yaml`, so the factory clones it and runs its CI once on `main` to record a green baseline.

### 4. Write your first card

Press <kbd>n</kbd> (or **New card**) and write something small, with at least one acceptance criterion:

> **Add a /health endpoint**
> Return 200 so the preview can be probed.
> *Given* the server is running, *when* I GET `/health`, *then* it returns 200 and `{"ok":true}`.

Drag the card to **Ready**.

### 5. Watch it move

The Spec Checker reads the card, the Planner writes a plan, the Implementer builds it, CI runs, the Reviewer checks the diff, and Verifying runs a preview and Playwright. Click the card to follow the live log in **Runs**, or read the plan, diff and checks in their tabs.

If an agent has a question, the card moves to **Needs you** and waits for your answer in its thread.

### 6. Approve and push

Low-risk cards push on their own once every check passes. Medium- and high-risk cards wait in **Needs you**. Review the evidence and press **Push** (or <kbd>a</kbd>).

The branch `factory/<KEY>` is pushed back into `sources/hello-web`, never onto the branch you have checked out.

### 7. Merge it yourself

Merge `factory/<KEY>` the way you normally would: a merge commit, a squash or a rebase all count. The factory fetches every 5 minutes and adds a **Merged** badge to the card. **Check for merges** on the board looks right away. Cards that depend on this one start after it is merged.

🎉 That's the whole loop. Now point it at a real repo.

### Use it on your own repo

- **A local repo.** Keep it under `./sources`, or set `FACTORY_SOURCE=~/code` in `.env` so the factory sees your whole code folder. (A symlink to a folder outside it does not work: the container cannot follow it.) Then choose **New project** and pick the repo. You can also run `factory add .` from inside the repo (install the command with `make install`).
- **A remote repo.** Put an SSH deploy key with write access at `keys/id_ed25519` (and optionally `keys/known_hosts`), then choose **New project › Clone from a URL**, or run `factory add --url` in a clone of it. Only the `factory-git` user inside the container can read the key.

For a repo without a `.factory/factory.yaml`, the factory scans it and drafts `.factory/factory.yaml` and `.factory/memory/`. Edit the drafts in **Project setup** and approve. The setup branch is pushed; merge it when you're ready. If the repo has hooks or MCP servers, the factory waits for you to confirm them first.

**More accounts.** If you use more than one account (say personal and work), add one with **Add account** on the agent card. Each account gets its own CLI config folder, and the active one is used for every run.

**Other pages.** **Ideas** turns a rough idea into draft cards through a chat with the Ticket Writer. **Run** starts your app from any branch or card worktree. **Metrics** tracks throughput week by week.

## Risk and gates

Each card gets a risk tier: the higher of the Planner's tier and a rule-based tier. Rules can raise a tier, and nothing an agent says can lower it. Auth, payments, migrations, dependency manifests, CI config, `.factory/`, `CLAUDE.md` and `AGENTS.md` are high risk.

| Tier | Plan approval | Push |
| --- | --- | --- |
| 🟢 Low | No | Automatic after CI, review, preview and Playwright pass |
| 🟡 Medium | No | You approve |
| 🔴 High | Yes | You approve |

## Security model

- **Three OS users in one container.**
  - `factory` runs the server and owns the database.
  - `agent` runs the CLIs, CI, previews and every git command inside a project.
  - `factory-git` runs `factory gitd`, the only process that can read the push key. gitd pushes only `factory/*` branches, from its own mirror.
- **Network.**
  - The board listens on `127.0.0.1:7777` only.
  - The API refuses unknown Host headers, cross-origin writes and non-JSON writes.
  - An optional egress firewall (`FACTORY_FIREWALL=1`, needs `NET_ADMIN` and `NET_RAW`) limits outbound traffic to the vendor APIs, package registries and GitHub.
- **What it doesn't protect against.** Agents in Building can run shell commands as `agent`, so a malicious repo could read that user's CLI sign-in files. Use thefactory only with repos you trust.
- **Repo hooks and MCP servers.** `claude -p` runs a repo's hooks and MCP servers without asking, so setup lists them and waits for your confirmation.

More in [docs/security.md](docs/security.md).

## Development

```sh
make test          # Go unit and integration tests (scripted fake agents)
make test-race
make lint
make test-live     # adapter tests against your real, signed-in CLIs (uses a little of your plan)
make web           # build the board (pnpm via corepack; needs Node 22.22 or later, see web/.nvmrc)
make web-test
make dev-fake      # run on the host with fake agents at http://127.0.0.1:7777
make docker        # build the image
```

- **Single test:** `go test ./internal/engine -run TestFixerLoopAndMediumPushGate -v`.
- **Layout:**
  - `cmd/factory`: the binary (`serve`, `gitd`)
  - `internal/engine`: the scheduler and blueprints
  - `internal/backend`: the CLI adapters
  - `internal/api`: HTTP and SSE
  - `api/openapi.yaml`: the API contract
  - `web/`: the React board
  - `factory-skills/`: the role skills
  - `deploy/`: the image

The design lives in [docs/](docs/README.md): start with the [overview](docs/overview.md) and [architecture](docs/architecture.md).

## Credits

thefactory runs Claude Code and Codex; it is not affiliated with Anthropic or OpenAI. The role skills adapt [mattpocock/skills](https://github.com/mattpocock/skills) and [pstack](https://github.com/cursor/plugins/tree/main/pstack) (both MIT); see [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

## License

[Apache-2.0](LICENSE).
