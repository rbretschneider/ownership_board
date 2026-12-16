-- When someone archived a deployed ticket; '' means never. Archived tickets
-- leave the board, as do tickets deployed more than 30 days ago (that rule is
-- in the board query, so nothing has to mark them).
ALTER TABLE tickets ADD COLUMN archived_at TEXT NOT NULL DEFAULT '';
