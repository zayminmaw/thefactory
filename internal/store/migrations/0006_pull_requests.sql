-- Pull requests the factory opened (docs/github.md). auto_merge is decided
-- at push time; merge_wait_since is when the merge watcher started waiting
-- on running checks (0 when not waiting).
ALTER TABLE cards ADD COLUMN pr_number INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cards ADD COLUMN pr_url TEXT NOT NULL DEFAULT '';
ALTER TABLE cards ADD COLUMN auto_merge INTEGER NOT NULL DEFAULT 0;
ALTER TABLE cards ADD COLUMN merge_wait_since INTEGER NOT NULL DEFAULT 0;
