-- P9-2 M-4: a database backup is no longer only one schema's dump. A
-- full-instance export (MariaDB --all-databases, PostgreSQL pg_dumpall) has no
-- child database row, so the catalogue needs the server it belongs to and the
-- scope that says which of the two it is.
--
-- Existing rows keep their meaning: scope='database' and the parent server
-- backfilled from sp_databases. No foreign key, like every other child table
-- here: deleting a server or a schema must not cascade into retained dumps.
ALTER TABLE sp_database_backups ADD COLUMN server_id TEXT NOT NULL DEFAULT '';
ALTER TABLE sp_database_backups ADD COLUMN scope TEXT NOT NULL DEFAULT 'database';

-- Older rows predate server_id; copy it from the schema they were taken from.
-- A row whose schema is already gone keeps an empty server_id rather than
-- inventing one.
UPDATE sp_database_backups
   SET server_id = (
       SELECT server_id FROM sp_databases
        WHERE sp_databases.id = sp_database_backups.database_id)
 WHERE server_id = '' AND database_id <> '';

-- One server's instance backups, newest first.
CREATE INDEX IF NOT EXISTS idx_sp_database_backups_server_scope
    ON sp_database_backups(node_id, server_id, scope, created_at);
