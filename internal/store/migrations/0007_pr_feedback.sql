-- Keeping a pushed branch current and acting on pull request feedback
-- (docs/github.md). refresh_count counts the rebases the factory started on
-- its own; feedback_rounds counts reworks started by PR feedback;
-- feedback_seen_at is GitHub's time (RFC 3339, UTC) of the newest feedback
-- already handled.
ALTER TABLE cards ADD COLUMN refresh_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cards ADD COLUMN feedback_rounds INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cards ADD COLUMN feedback_seen_at TEXT NOT NULL DEFAULT '';
