# Data model, API and config

## SQLite tables

| Table | Key columns |
| --- | --- |
| `projects` | id, name, repo\_url or source\_path, default\_branch, clone\_path, settings\_json |
| `cards` | id, project\_id, key (`FAC-42`), title, description, type, priority, column, risk\_tier, blocked\_by\_json, backend\_overrides\_json, created\_at, updated\_at |
| `acceptance_criteria` | id, card\_id, ac\_key (`AC-1`), given, when, then, locked |
| `card_events` | id, card\_id, from\_column, to\_column, actor (human, role, system), reason, at |
| `thread_messages` | id, card\_id, author (human or role), body, kind (question, answer, note), at |
| `runs` | id, card\_id, role, backend, model, attempt, status (running, succeeded, failed, cancelled, stalled, rate\_limited), exit\_code, started\_at, ended\_at, cost\_estimate\_usd, session\_id |
| `run_events` | run\_id, seq, type, payload (compressed JSON) |
| `artifacts` | id, card\_id, run\_id, kind (plan, review, ci\_log, playwright\_report, changelog, contract\_tests), path or blob, sha256 |
| `gates` | id, card\_id, kind, status (open, approved, rejected), decided\_by, decided\_at, note |
| `failure_signatures` | hash, project\_id, sample\_text, first\_seen, count |
| `memory_proposals` | id, project\_id, diff, evidence\_json, status |
| `backends` | name, version, signed\_in, rate\_limited\_until, last\_check |
| `secrets` | name, value (path of the push key only; never agent credentials) |
| `signature_hits`, `review_findings`, `flaky_tests` | Which cards hit each failure signature or reviewer finding, and flaky tests (Librarian evidence) |
| `card_notes` | Implementer notes for the Fixer (never shown to the Reviewer) |
| `idea_sessions` | Ticket Writer chats |

## HTTP API (served on loopback by default)

The full contract is `api/openapi.yaml`; the board's TypeScript client is generated from it and a Go test validates live responses against it. Main routes:


- `GET/POST /api/projects`, `GET/PATCH/DELETE /api/projects/{id}` (DELETE removes the project from the factory, see [setup.md](setup.md#removing-a-project))
- `GET/POST /api/projects/{id}/cards`, `GET/PATCH/DELETE /api/cards/{id}`
- `POST /api/cards/{id}/move` with `{to_column}`; the server checks the move is allowed
- `POST /api/cards/{id}/thread` (answer a question)
- `POST /api/gates/{id}/approve`, `POST /api/gates/{id}/reject`
- `GET /api/cards/{id}/runs`, `GET /api/runs/{id}/events` (paged)
- `GET /api/stream` (SSE): card moves, run events, backend status
- `POST /api/runs/{id}/cancel`
- `GET /api/backends`, `POST /api/backends/{name}/check`
- `POST /api/ideas` (Ticket Writer chat turn), `GET /api/ideas/{id}`
- `GET/PUT /api/projects/{id}/setup`, `POST /api/projects/{id}/baseline`, `PUT /api/projects/{id}/columns/{column}/mode`
- `GET /api/projects/{id}/metrics`, `GET/PATCH /api/settings`, `GET /api/terminal` (WebSocket sign-in terminal, the fallback to the command each backend reports in `sign_in`)

The API refuses requests whose Host is not loopback (DNS rebinding), cross-origin mutations, and non-JSON mutations (CSRF).

## `.factory/factory.yaml` (per project, in git)

```yaml
version: 1
commands:
  setup: pnpm install --frozen-lockfile
  lint: pnpm lint
  typecheck: pnpm tsc --noEmit
  test: pnpm vitest run
  test_related: pnpm vitest related --run {files}
  e2e: pnpm playwright test              # BASE_URL points at the card's preview
  build: pnpm build
preview:
  start: pnpm preview --port {port}
  ready_url: http://localhost:{port}/
  smoke: [/, /login]
roles:
  spec_checker: { backend: claude, tier: small }
  planner:      { backend: claude, tier: strong, effort: high }   # effort overrides the tier's
  implementer:  { backend: claude, tier: mid }
  fixer:        { backend: claude, tier: mid, max_tries: 3 }
  reviewer:     { backend: codex,  tier: strong, max_rounds: 2 }
  test_author:  { enabled: true, mode: visible }   # or holdout
  librarian:    { every_runs: 20 }
risk:
  high_paths: ["migrations/**", "src/auth/**", "src/payments/**"]
  medium_if: { files_over: 10, lines_over: 300 }
protected_paths: [".factory/**", ".github/**"]   # .factory/run/ is always exempt
hooks:
  after_create: pnpm install --frozen-lockfile    # 10 min timeout
  before_run: ""                                  # 60 s timeouts for the rest
  after_run: ""
  before_remove: ""
```

Path patterns (`risk.high_paths`, `protected_paths`) are doublestar globs. A pattern that does not parse is rejected when `factory.yaml` loads. A card whose worktree holds a `factory.yaml` that cannot be loaded stops in Needs you with the error; it never falls back to defaults. If a malformed pattern reaches the risk rules anyway, it counts as a match, so it raises the tier rather than passing silently.

Factory-wide settings (ports, concurrency, tier-to-model mapping, retention, each backend's accounts and the active one) live in a separate file, `/data/settings.yaml` in the volume, not in the target repo.
