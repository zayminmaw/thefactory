# thefactory

thefactory is a self-hosted kanban board that turns cards into reviewed, tested branches. It runs your own signed-in Claude Code and Codex CLIs through fixed roles and gates. You write and accept cards, answer questions and approve risky work. You always open and merge the pull request yourself.

Deterministic code owns the pipeline: the factory creates worktrees, runs CI, computes risk, pushes branches and moves cards. Agents fill only the steps that need judgment. Each one is a fresh, non-interactive CLI session with one role skill.

```
To do → Ready → Planning → Building → Review → Verifying → Done
                     ↘ Needs you: questions, plan and push approvals, escalations ↙
```

The design is in [docs/](docs/README.md).

## Quick start

You need Docker (Docker Desktop on macOS and Windows).

```sh
docker compose up -d --build
open http://localhost:7777
```

1. **Sign in to the agents.** Open **Agents**. Each agent card shows the vendor's own sign-in command for you to run in your terminal, e.g. `docker compose exec -u agent factory claude auth login`, or `codex login --device-auth` for Codex. You can also open it in a terminal on the page. You finish sign-in in your browser, then press **Check**. If you use more than one account (say personal and work), add one with **Add account**. Each account gets its own CLI config folder, and the active one is used for every run. thefactory never reads, stores or relays your credentials; the CLIs keep them in their own folders on the `agent-home` volume. For Codex device login, first turn on device-code sign-in in your ChatGPT security settings. Instead of a subscription, you can put `ANTHROPIC_API_KEY` or `OPENAI_API_KEY` in a `.env` file; that usage is billed to your API account.
2. **Add a project.**
   - *Local repo:* keep it under `./sources`, or set `FACTORY_SOURCE=~/code` in `.env` so the factory sees your whole code folder. (A symlink to a folder outside it does not work: the container cannot follow it.) Then choose **New project** and pick the repo, like opening a folder in an editor. Or, from a terminal inside the repo, run `factory add .` (install it with `make install`). Card branches (`factory/<KEY>`) are pushed back into that repo, never to the branch you have checked out.
   - *Remote repo:* put an SSH deploy key with write access at `keys/id_ed25519` (optionally `keys/known_hosts`), then choose **New project › Clone from a URL**, or run `factory add --url` in a clone of it. Only the `factory-git` user inside the container can read the key.
3. **Review the setup.** For an existing repo, the factory scans it and drafts `.factory/factory.yaml` and `.factory/memory/`. It also runs your CI on the default branch. Edit the drafts in **Project setup**, then approve. The setup branch is pushed; merge it when you're ready.
4. **Write a card** with acceptance criteria and drag it to **Ready**.

To try it on a small sample app:

```sh
examples/setup-sample.sh        # creates ./sources/hello-web as a git repo
# then pick hello-web in New project, or: cd sources/hello-web && factory add .
```

## Risk and gates

Each card gets a risk tier: the higher of the Planner's tier and a rule-based tier. Rules can raise a tier, and nothing an agent says can lower it. Auth, payments, migrations, dependency manifests, CI config, `.factory/`, `CLAUDE.md` and `AGENTS.md` are high risk.

| Tier | Plan approval | Push |
| --- | --- | --- |
| Low | No | Automatic after CI, review, preview and Playwright pass |
| Medium | No | You approve |
| High | Yes | You approve |

Everything that waits on you lands in **Needs you**, with the evidence on one screen: the plan, the diff, CI output, review findings, the Playwright report and the preview link.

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

thefactory runs Claude Code and Codex; it is not affiliated with Anthropic or OpenAI. The role skills adapt [mattpocock/skills](https://github.com/mattpocock/skills) and [pstack](https://github.com/cursor/plugins/tree/main/pstack) (both MIT); see [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

## License

[Apache-2.0](LICENSE).
