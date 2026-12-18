# Security

The container is the sandbox, and agents in Building can run shell commands. Anthropic's own dev container docs warn that a malicious project running without permission prompts could read anything in the container, including the Claude Code credentials. The factory limits that risk; it cannot remove it.

| Threat | Control |
| --- | --- |
| Agent reads or leaks CLI credentials | Agents run as the non-root `agent` user. Credentials live in that user's home volume; the factory never copies them into env vars or worktrees. Document: use the factory only with repos you trust. |
| Agent takes over the server through the repo | Every git, CI and preview command inside a project runs as `agent`, never as the server's user, so repo-controlled config and hooks cannot run with the server's rights. The server reads agent-written files only through a reader that refuses symlinks and paths outside the worktree. |
| Agent gets the push credential | The GitHub token and the SSH key belong to OS user `factory-git`, which only `factory gitd` runs as; the server hands the token to gitd once and keeps no copy; agent processes run as another user and cannot read it (the Symphony spec gives the same advice for tracker credentials). Agents commit locally; only the factory pushes. |
| Agent edits its own guardrails | Protected paths (`.factory/**`, CI config, contract tests) fail the run if changed without a card that allows it. Factory skills are read-only in the image. |
| Prompt injection from card text, issue text or repo files | Card text is passed as data in the context pack, under a fixed heading. Read-only roles cannot write or run shell commands. Risk tiers catch sensitive diffs whatever the cause. |
| Prompt injection through pull request feedback | Reviews and comments on a factory PR reach the Implementer only as the card's hint, labelled as text written on GitHub that requests changes to this change. By default each new batch waits for the human (PR feedback gate); the automatic mode is per project, caps reworks at three per card, and its switch warns that anyone who can comment can then make agents run. |
| Network exfiltration | Optional egress firewall, modeled on the [reference dev container](https://code.claude.com/docs/en/devcontainer) `init-firewall.sh`. It needs the `NET_ADMIN` and `NET_RAW` capabilities, so it is opt-in. The allowlist covers the vendors' API domains, package registries and GitHub. |
| Repo hooks and MCP servers run without a prompt | `claude -p` without `--bare` runs the repo's `.claude/settings.json` hooks and `.mcp.json`. Setup lists any it finds and asks the user to confirm before the first run. |
| Board exposed on the network | The compose file publishes the port on `127.0.0.1` only. Exposing it on the network needs an explicit setting and a password. |
| Docker socket access | Off by default; enabling it (for service containers) shows a warning that it grants host-level Docker control. |
