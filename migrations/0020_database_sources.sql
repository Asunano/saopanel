-- 0020_database_sources: the M4-A read-only database registry.
--
-- This table is the panel's index of databases the operator explicitly
-- registered. It is not a copy of any target database and holds no secret
-- material: SQLite stores a canonical file path; future engines store a
-- 0600 secret-file reference and a redacted DSN.
CREATE TABLE IF NOT EXISTS sp_database_sources (
    id              TEXT    PRIMARY KEY,
    engine          TEXT    NOT NULL,
    display_name    TEXT    NOT NULL,
    dsn_redacted    TEXT    NOT NULL DEFAULT '',
    secret_ref      TEXT    NOT NULL DEFAULT '',
    sqlite_path     TEXT    NOT NULL DEFAULT '',
    query_enabled   INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    last_ok_at      INTEGER NOT NULL DEFAULT 0,
    last_error_code TEXT    NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS sp_database_sources_created
    ON sp_database_sources(created_at);
