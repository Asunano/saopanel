-- 0028_database_server_backups: retained logical dumps for server-first databases.
--
-- A server-first database can have more than one retained SQL dump. The file
-- stays under state/backups/databases/<server-id>/<database-name>/; this table
-- is the catalog the panel can list after a restart, including the asynchronous
-- job that produced it. It stores no credentials and no absolute paths.

CREATE TABLE IF NOT EXISTS sp_database_server_backups (
    server_id     TEXT    NOT NULL,
    database_name TEXT    NOT NULL,
    backup_name   TEXT    NOT NULL,
    job_id        TEXT    NOT NULL DEFAULT '',
    size_bytes    INTEGER NOT NULL DEFAULT 0,
    state         TEXT    NOT NULL DEFAULT 'queued',
    error_code    TEXT    NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL,
    PRIMARY KEY (server_id, database_name, backup_name),
    FOREIGN KEY (server_id) REFERENCES sp_database_servers(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS sp_database_server_backups_list
    ON sp_database_server_backups(server_id, database_name, created_at);
