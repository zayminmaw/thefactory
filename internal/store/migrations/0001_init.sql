-- Times are Unix milliseconds. JSON columns hold JSON text.

CREATE TABLE projects (
  id              INTEGER PRIMARY KEY,
  name            TEXT NOT NULL UNIQUE,
  key_prefix      TEXT NOT NULL,
  repo_url        TEXT NOT NULL DEFAULT '',
  source_path     TEXT NOT NULL DEFAULT '',
  default_branch  TEXT NOT NULL DEFAULT 'main',
  clone_path      TEXT NOT NULL,
  settings_json   TEXT NOT NULL DEFAULT '{}',
  next_card_num   INTEGER NOT NULL DEFAULT 1,
  status          TEXT NOT NULL DEFAULT 'new',  -- new | cloning | onboarding | ready | error
  status_detail   TEXT NOT NULL DEFAULT '',
  created_at      INTEGER NOT NULL
);

CREATE TABLE cards (
  id                     INTEGER PRIMARY KEY,
  project_id             INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  key                    TEXT NOT NULL UNIQUE,
  title                  TEXT NOT NULL,
  description            TEXT NOT NULL DEFAULT '',
  type                   TEXT NOT NULL DEFAULT 'feature',
  priority               INTEGER NOT NULL DEFAULT 2,
  labels_json            TEXT NOT NULL DEFAULT '[]',
  column_name            TEXT NOT NULL DEFAULT 'todo',
  position               REAL NOT NULL DEFAULT 0,
  risk_tier              TEXT NOT NULL DEFAULT '',
  planner_tier           TEXT NOT NULL DEFAULT '',
  rule_tier              TEXT NOT NULL DEFAULT '',
  risk_reasons_json      TEXT NOT NULL DEFAULT '[]',
  blocked_by_json        TEXT NOT NULL DEFAULT '[]',
  backend_overrides_json TEXT NOT NULL DEFAULT '{}',
  run_state              TEXT NOT NULL DEFAULT 'idle',  -- idle | running
  held_for               TEXT NOT NULL DEFAULT '',      -- next column, when that column is manual
  spec_requested         INTEGER NOT NULL DEFAULT 0,
  return_column          TEXT NOT NULL DEFAULT '',
  review_round           INTEGER NOT NULL DEFAULT 0,
  allow_protected        INTEGER NOT NULL DEFAULT 0,
  test_author            INTEGER,                       -- NULL: project default
  is_draft               INTEGER NOT NULL DEFAULT 0,
  kind                   TEXT NOT NULL DEFAULT 'normal', -- normal | initializer | baseline | setup | librarian
  branch                 TEXT NOT NULL DEFAULT '',
  worktree_path          TEXT NOT NULL DEFAULT '',
  pushed_sha             TEXT NOT NULL DEFAULT '',
  merged                 INTEGER NOT NULL DEFAULT 0,
  preview_port           INTEGER NOT NULL DEFAULT 0,
  stage_attempt          INTEGER NOT NULL DEFAULT 0,
  hint                   TEXT NOT NULL DEFAULT '',
  done_at                INTEGER,
  created_at             INTEGER NOT NULL,
  updated_at             INTEGER NOT NULL
);
CREATE INDEX cards_project_column ON cards(project_id, column_name);

CREATE TABLE acceptance_criteria (
  id         INTEGER PRIMARY KEY,
  card_id    INTEGER NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
  ac_key     TEXT NOT NULL,
  given_text TEXT NOT NULL DEFAULT '',
  when_text  TEXT NOT NULL DEFAULT '',
  then_text  TEXT NOT NULL DEFAULT '',
  locked     INTEGER NOT NULL DEFAULT 0,
  UNIQUE(card_id, ac_key)
);

CREATE TABLE card_events (
  id          INTEGER PRIMARY KEY,
  card_id     INTEGER NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
  from_column TEXT NOT NULL,
  to_column   TEXT NOT NULL,
  actor       TEXT NOT NULL,   -- human | system | <role>
  reason      TEXT NOT NULL DEFAULT '',
  at          INTEGER NOT NULL
);
CREATE INDEX card_events_card ON card_events(card_id);

CREATE TABLE thread_messages (
  id      INTEGER PRIMARY KEY,
  card_id INTEGER NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
  author  TEXT NOT NULL,       -- human | <role> | system
  body    TEXT NOT NULL,
  kind    TEXT NOT NULL,       -- question | answer | note
  at      INTEGER NOT NULL
);
CREATE INDEX thread_messages_card ON thread_messages(card_id);

CREATE TABLE runs (
  id                INTEGER PRIMARY KEY,
  project_id        INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  card_id           INTEGER REFERENCES cards(id) ON DELETE CASCADE,
  role              TEXT NOT NULL,
  backend           TEXT NOT NULL DEFAULT '',
  model             TEXT NOT NULL DEFAULT '',
  attempt           INTEGER NOT NULL DEFAULT 1,
  status            TEXT NOT NULL,  -- running | succeeded | failed | cancelled | stalled
  exit_code         INTEGER,
  error             TEXT NOT NULL DEFAULT '',
  num_turns         INTEGER NOT NULL DEFAULT 0,
  started_at        INTEGER NOT NULL,
  ended_at          INTEGER,
  cost_estimate_usd REAL NOT NULL DEFAULT 0,
  session_id        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX runs_card ON runs(card_id);
CREATE INDEX runs_started ON runs(started_at);

CREATE TABLE run_events (
  run_id  INTEGER NOT NULL REFERENCES runs(id) ON DELETE CASCADE,
  seq     INTEGER NOT NULL,
  type    TEXT NOT NULL,
  payload BLOB NOT NULL,       -- gzip-compressed JSON
  at      INTEGER NOT NULL,
  PRIMARY KEY (run_id, seq)
);

CREATE TABLE artifacts (
  id         INTEGER PRIMARY KEY,
  card_id    INTEGER REFERENCES cards(id) ON DELETE CASCADE,
  run_id     INTEGER REFERENCES runs(id) ON DELETE SET NULL,
  kind       TEXT NOT NULL,   -- plan | plan_json | spec | review | ci_log | playwright_report | changelog | contract_tests | diff | questions
  name       TEXT NOT NULL DEFAULT '',
  path       TEXT NOT NULL DEFAULT '',
  blob       BLOB,
  sha256     TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
);
CREATE INDEX artifacts_card ON artifacts(card_id, kind);

CREATE TABLE gates (
  id            INTEGER PRIMARY KEY,
  project_id    INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  card_id       INTEGER REFERENCES cards(id) ON DELETE CASCADE,
  kind          TEXT NOT NULL,   -- spec_questions | plan_approval | push_approval | fixer_exhausted | review_exhausted | memory_proposal | escalation | setup_approval
  status        TEXT NOT NULL DEFAULT 'open',  -- open | approved | rejected
  return_column TEXT NOT NULL DEFAULT '',
  summary       TEXT NOT NULL DEFAULT '',
  payload_json  TEXT NOT NULL DEFAULT '{}',
  opened_at     INTEGER NOT NULL,
  decided_by    TEXT NOT NULL DEFAULT '',
  decided_at    INTEGER,
  note          TEXT NOT NULL DEFAULT ''
);
CREATE INDEX gates_status ON gates(status, opened_at);

CREATE TABLE failure_signatures (
  hash        TEXT NOT NULL,
  project_id  INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  sample_text TEXT NOT NULL,
  first_seen  INTEGER NOT NULL,
  last_seen   INTEGER NOT NULL,
  count       INTEGER NOT NULL DEFAULT 1,
  PRIMARY KEY (project_id, hash)
);

CREATE TABLE signature_hits (
  project_id INTEGER NOT NULL,
  hash       TEXT NOT NULL,
  card_id    INTEGER NOT NULL,
  run_id     INTEGER,
  at         INTEGER NOT NULL
);
CREATE INDEX signature_hits_hash ON signature_hits(project_id, hash);

CREATE TABLE review_findings (
  id          INTEGER PRIMARY KEY,
  project_id  INTEGER NOT NULL,
  card_id     INTEGER NOT NULL,
  run_id      INTEGER,
  finding_key TEXT NOT NULL,   -- hash of the normalized finding text
  body        TEXT NOT NULL,
  at          INTEGER NOT NULL
);
CREATE INDEX review_findings_key ON review_findings(project_id, finding_key);

CREATE TABLE flaky_tests (
  id         INTEGER PRIMARY KEY,
  project_id INTEGER NOT NULL,
  card_id    INTEGER,
  step       TEXT NOT NULL,
  sample     TEXT NOT NULL,
  at         INTEGER NOT NULL
);

CREATE TABLE card_notes (
  id      INTEGER PRIMARY KEY,
  card_id INTEGER NOT NULL REFERENCES cards(id) ON DELETE CASCADE,
  run_id  INTEGER,
  body    TEXT NOT NULL,
  at      INTEGER NOT NULL
);

CREATE TABLE memory_proposals (
  id            INTEGER PRIMARY KEY,
  project_id    INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  title         TEXT NOT NULL DEFAULT '',
  diff          TEXT NOT NULL,
  evidence_json TEXT NOT NULL DEFAULT '{}',
  status        TEXT NOT NULL DEFAULT 'open',
  created_at    INTEGER NOT NULL
);

CREATE TABLE backends (
  name               TEXT PRIMARY KEY,
  version            TEXT NOT NULL DEFAULT '',
  signed_in          INTEGER NOT NULL DEFAULT 0,
  rate_limited_until INTEGER,
  last_check         INTEGER,
  detail             TEXT NOT NULL DEFAULT ''
);

CREATE TABLE idea_sessions (
  id            INTEGER PRIMARY KEY,
  project_id    INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  backend       TEXT NOT NULL,
  session_id    TEXT NOT NULL DEFAULT '',
  messages_json TEXT NOT NULL DEFAULT '[]',
  created_at    INTEGER NOT NULL,
  updated_at    INTEGER NOT NULL
);

CREATE TABLE counters (
  name  TEXT PRIMARY KEY,
  value INTEGER NOT NULL
);
