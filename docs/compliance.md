# Subscription and licensing compliance

The factory may run the **unmodified official CLIs** that the user has signed into themselves. It must never handle, store or proxy their credentials. This rule shapes the whole adapter layer.

## Anthropic (Claude Code)

Per the [Claude Code legal and compliance page](https://code.claude.com/docs/en/legal-and-compliance):

- Allowed: an end user signing in to the unmodified Claude Code binary with their own subscription, including when a platform hosts Claude Code.
- Not allowed: a third-party app offering Claude.ai login, routing requests through a user's Free/Pro/Max/Ultra plan on their behalf, or collecting, storing or intermediating Claude.ai credentials or session tokens. Sign-in must finish through Anthropic's own flow.
- Products built on the Agent SDK should use API keys. **The factory therefore spawns the `claude` CLI, not the Agent SDK, for subscription users.**
- Plan limits "assume ordinary, individual usage". The factory defaults to low concurrency (see Architecture).
- The binary must not be modified, and its built-in sign-in methods must not be removed.
- Naming: you may say the product "runs Claude Code", but you may not use the Claude Code or Anthropic names or logos in the product's name or logo.

What this means for the factory:

| Rule | How the factory complies |
| --- | --- |
| Sign-in through Anthropic's flow | The user runs the CLI's own `claude auth login` in the container (`docker compose exec -u agent factory ...`), or the board opens the same command in a terminal on the page. The CLI stores its own credentials in a Docker volume that it alone reads. A named account is a separate `CLAUDE_CONFIG_DIR` folder in that volume. The factory sets the variable and never reads the folder. |
| No credential handling | The factory never reads, copies or logs `~/.claude`, an account's `~/.claude-<name>` or `CLAUDE_CODE_OAUTH_TOKEN`. It only checks login state by running the CLI. |
| API key path | Users may set `ANTHROPIC_API_KEY` in `.env`. That usage is billed to them. |
| `--bare` mode | Not used with subscriptions. Per the [headless docs](https://code.claude.com/docs/en/headless), bare mode ignores claude.ai login and `CLAUDE_CODE_OAUTH_TOKEN`. Allowed only with an API key. |
| One person per instance | The factory is single-user. Shared instances that pool one subscription are out of scope and documented as unsupported. |

## OpenAI (Codex CLI)

- Codex supports ChatGPT sign-in for subscription access and API keys for usage-based access ([Codex auth](https://learn.chatgpt.com/docs/auth)).
- In a container, sign in with `codex login --device-auth`. Device-code login must first be turned on in ChatGPT security settings (or by a workspace admin).
- Codex caches credentials in `~/.codex/auth.json` and refreshes them during use. OpenAI documents reusing that file on trusted CI runners ([Codex CI/CD auth](https://developers.openai.com/codex/auth/ci-cd-auth)). The factory keeps it in a volume and never reads it.
- Open item: confirm OpenAI's current terms on unattended, parallel `codex exec` runs under a ChatGPT plan before v1 ships. The research found no Codex-specific rule.

## Project license

**Apache-2.0.** It is as permissive as MIT, but it adds an explicit patent grant from every contributor and ends that grant for anyone who sues over patents. That matters for a tool that runs AI-written code and invites outside contributors. It also requires modified files to be marked, so forks stay traceable. Trade-off: Apache-2.0 code cannot be combined with GPLv2-only projects (it can with GPLv3). A switch to MIT stays possible only while you are the sole copyright holder, so decide before taking outside PRs, or require a CLA.
