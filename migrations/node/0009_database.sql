-- 0009_database: the agent-side database registry (P4d-1).
--
-- Three tables: sp_database_servers is an engine instance the node manages or
-- has adopted, sp_databases is one schema on that instance, and
-- sp_database_backups is the catalogue of SQL dumps taken from one schema.
--
-- This is the node copy of the panel's server-first model (0025_database_servers,
-- 0026_database_server_auth_mode, 0028_database_server_backups), not a strict
-- copy:
--
--   * node_id is the agent's own id. A node database belongs to exactly one
--     agent; the repository stamps its id on every write and a caller cannot
--     choose it (agent-data-ownership §2.8). The panel's `DEFAULT 'local'` is
--     deliberately absent: an empty node_id must fail, not silently mean local.
--   * No credential is stored. `secret_ref` is an agent-local file reference
--     (state/secrets/databases/, 0600) and the repository refuses a value that
--     looks like a DSN. There is no password, admin DSN or monitor DSN column;
--     the panel reads none of them after migrate.database=agent.
--   * version is the engine version (API `engine_version`), not a counter.
--     resource_version is the concurrency version (API `version`, the number in
--     `"db:<server_id>:<resource_version>"`); only a successful server write
--     moves it (agent-api §7.6, §7.7).
--   * The panel's `state`, `last_ok_at`, `capabilities_json`, `app_id` and
--     `auth_mode` columns are not migrated. They describe the panel's own probe
--     loop and app catalogue; a node-side service that needs one gets it in a
--     later migration rather than here with a guessed default.
--   * sp_database_backups is per database (`database_id`) rather than the
--     panel's per (server_id, database_name) key. A backup belongs to the row
--     it was taken from, and the id is addressable by the API. It carries no
--     resource_version: a dump is content plus a state, and the write
--     precondition for backup actions is the parent server's If-Match
--     (agent-api §7.7). `path` is the agent-local archive path, never a URL;
--     the bytes are never in this database.
--
-- No foreign keys. The node database intentionally does not cascade: deleting a
-- server must not silently destroy its database and backup rows, and deleting a
-- schema must not silently destroy retained dumps. The service layer sequences
-- the deletes and refuses one that still has children.
--
-- This file must stay compatible with splitStatements: no triggers and no
-- embedded semicolons outside statements. Timestamps are INTEGER unix
-- milliseconds, like every other node table. No column has a CHECK constraint:
-- the closed sets (engine, management_mode, backup state) are validated by
-- internal/core/databaserepo, exactly once, where the write is.

CREATE TABLE IF NOT EXISTS sp_database_servers (
    id               TEXT    PRIMARY KEY NOT NULL,
    node_id          TEXT    NOT NULL,
    -- mariadb/postgresql/sqlite; the repository rejects anything else
    engine           TEXT    NOT NULL,
    name             TEXT    NOT NULL,
    -- host:port or a socket path; empty when the engine has no listener
    listen           TEXT    NOT NULL DEFAULT '',
    -- managed: the node installed and owns it; adopted: existing instance;
    -- readonly: reachable but never written
    management_mode  TEXT    NOT NULL,
    -- the engine version the node observed, e.g. "11.4.2"; never a counter
    version          TEXT    NOT NULL DEFAULT '',
    -- agent-local 0600 file holding the admin DSN; empty when not needed
    secret_ref       TEXT    NOT NULL DEFAULT '',
    resource_version INTEGER NOT NULL DEFAULT 1,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL
);

-- The servers page lists by node and groups by engine; node_id leads because
-- every row of this database belongs to the same agent.
CREATE INDEX IF NOT EXISTS idx_sp_database_servers_node
    ON sp_database_servers(node_id, engine);

CREATE TABLE IF NOT EXISTS sp_databases (
    id               TEXT    PRIMARY KEY NOT NULL,
    node_id          TEXT    NOT NULL,
    server_id        TEXT    NOT NULL,
    name             TEXT    NOT NULL,
    charset          TEXT    NOT NULL DEFAULT '',
    -- free-form note: application/site purpose, never used as a key
    purpose          TEXT    NOT NULL DEFAULT '',
    resource_version INTEGER NOT NULL DEFAULT 1,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL
);

-- A schema name is unique on one server: two rows for the same name would make
-- the engine's catalog and this table disagree about what exists. node_id is in
-- the key because it is part of every row's identity, and a duplicated id here
-- is ErrExists in the repository, not a silent second row.
CREATE UNIQUE INDEX IF NOT EXISTS sp_databases_server_name
    ON sp_databases(node_id, server_id, name);

-- The child list of one server.
CREATE INDEX IF NOT EXISTS idx_sp_databases_server
    ON sp_databases(node_id, server_id);

CREATE TABLE IF NOT EXISTS sp_database_backups (
    id          TEXT    PRIMARY KEY NOT NULL,
    node_id     TEXT    NOT NULL,
    database_id TEXT    NOT NULL,
    name        TEXT    NOT NULL,
    -- agent-local archive path; the catalogue never stores bytes or a URL
    path        TEXT    NOT NULL DEFAULT '',
    size_bytes  INTEGER NOT NULL DEFAULT 0,
    sha256      TEXT    NOT NULL DEFAULT '',
    -- queued/running/ready/failed/canceled/missing; the job owns transitions
    state       TEXT    NOT NULL DEFAULT 'queued',
    created_at  INTEGER NOT NULL
);

-- The backups list of one schema, newest first.
CREATE INDEX IF NOT EXISTS idx_sp_database_backups_database
    ON sp_database_backups(node_id, database_id, created_at);
