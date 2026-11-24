-- 0021_database_management: explicit admin credentials and management state.
--
-- Read-only DSNs remain in secret_ref. The admin DSN is a separate 0600 file;
-- this row stores only a reference and whether management was explicitly
-- enabled. Existing sources default to management disabled.
ALTER TABLE sp_database_sources ADD COLUMN management_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sp_database_sources ADD COLUMN admin_secret_ref TEXT NOT NULL DEFAULT '';
ALTER TABLE sp_database_sources ADD COLUMN managed_at INTEGER NOT NULL DEFAULT 0;
