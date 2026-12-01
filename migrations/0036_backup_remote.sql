-- 0036_backup_remote: remote-copy bookkeeping for the two backup catalogs.
--
-- The local archive remains the source of truth. These columns only record the
-- last upload attempt so a list page can say "remote copy available" or why it
-- is not. remote_key is a provider-relative key, never a URL or credential.

ALTER TABLE sp_site_backups ADD COLUMN remote_key TEXT NOT NULL DEFAULT '';
ALTER TABLE sp_site_backups ADD COLUMN remote_provider TEXT NOT NULL DEFAULT '';
ALTER TABLE sp_site_backups ADD COLUMN uploaded_at INTEGER;
ALTER TABLE sp_site_backups ADD COLUMN remote_error TEXT NOT NULL DEFAULT '';

ALTER TABLE sp_database_server_backups ADD COLUMN sha256 TEXT NOT NULL DEFAULT '';
ALTER TABLE sp_database_server_backups ADD COLUMN remote_key TEXT NOT NULL DEFAULT '';
ALTER TABLE sp_database_server_backups ADD COLUMN remote_provider TEXT NOT NULL DEFAULT '';
ALTER TABLE sp_database_server_backups ADD COLUMN uploaded_at INTEGER;
ALTER TABLE sp_database_server_backups ADD COLUMN remote_error TEXT NOT NULL DEFAULT '';
