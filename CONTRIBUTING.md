# Contributing

Thanks for helping. A few rules keep the factory trustworthy.

## Ground rules

- **The docs in `docs/` are the source of truth.** If a change alters a decision in one, update that doc in the same pull request.
- **Deterministic code owns the pipeline.** Moving cards, computing risk, running CI and pushing belong in Go, not in prompts or skills.
- **Never touch vendor credentials.** Code must not read, copy or log `~/.claude`, `~/.claude.json`, `CLAUDE_CODE_OAUTH_TOKEN` or `~/.codex/auth.json`. Check sign-in state only by running the CLI.
- **Don't hand-write API types.** Change `api/openapi.yaml`, run `make gen`, and keep `internal/api` passing its contract test.
- **Factory skills** live in `factory-skills/factory-<name>/SKILL.md` and must keep the `factory-` prefix. Vendored skills keep their upstream content and attribution.

## Checks

Run these before opening a pull request:

```sh
make lint test-race web-test
```

Adapter changes also need `make test-live` against the pinned CLI versions in `deploy/Dockerfile`. Say in the pull request that you ran it. To upgrade a pinned CLI, change the version in the Dockerfile and the "checked against" comment in its adapter in the same pull request.

## Sign-off

Contributions are accepted under the [Apache-2.0](LICENSE) license. Sign off each commit (`git commit -s`) to certify the [Developer Certificate of Origin](https://developercertificate.org/).
