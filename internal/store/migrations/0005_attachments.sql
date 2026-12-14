-- Images the human attaches to a card or to an idea chat message. The bytes
-- live here, like artifacts, so they go with the card or project. An upload
-- not yet sent with a chat message has neither card_id nor idea_session_id;
-- Prune drops those after a day. AUTOINCREMENT: an id is never reused, so the
-- board may cache an image by its id forever.
CREATE TABLE attachments (
  id              INTEGER PRIMARY KEY AUTOINCREMENT,
  project_id      INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  card_id         INTEGER REFERENCES cards(id) ON DELETE CASCADE,
  idea_session_id INTEGER REFERENCES idea_sessions(id) ON DELETE CASCADE,
  name            TEXT NOT NULL DEFAULT '',
  mime            TEXT NOT NULL,
  size            INTEGER NOT NULL,
  sha256          TEXT NOT NULL DEFAULT '',
  blob            BLOB NOT NULL,
  created_at      INTEGER NOT NULL
);
CREATE INDEX attachments_card ON attachments(card_id);
CREATE INDEX attachments_idea ON attachments(idea_session_id);
