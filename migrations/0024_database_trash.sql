-- 0024_database_trash: the recycle bin for registered database sources.
--
-- Deleting a registration used to remove the row and its DSN secret at once.
-- It now marks the row instead: the secret and the row stay for 30 days, so a
-- mistaken delete can be undone without asking the operator to paste a DSN
-- again. deleted_at is a Unix-millisecond timestamp, 0 means "live". The index
-- keeps the live-list queries (deleted_at = 0) and the trash query cheap.

ALTER TABLE sp_database_sources ADD COLUMN deleted_at INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS sp_database_sources_deleted ON sp_database_sources(deleted_at);
