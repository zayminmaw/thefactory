# Security

thefactory runs AI agents that execute shell commands inside a container. Read the "Security model" section of the [README](README.md) and the Security section of [SPEC.md](SPEC.md) before using it.

## Supported use

- **One person per instance.** Shared instances that pool one subscription are unsupported.
- **Trusted repos only.** A malicious repo can read the agent user's CLI sign-in files.
- **Loopback only by default.** To expose the board, set `network.exposed`, `network.password` and `network.allow_hosts` in `/data/settings.yaml`.

## Reporting a vulnerability

Please report vulnerabilities privately through the repository's security advisory form ("Report a vulnerability"), not in public issues. Include steps to reproduce and the affected version (`factory version`).
