-- 0025_database_servers: the server-first database model.
--
-- A source used to be one database reached through one DSN. A server is the
-- thing the panel installs and manages; its databases are children. The old
-- read-only registry stays in place for the legacy endpoints, but new writes
-- and the database page use these tables.

CREATE TABLE IF NOT EXISTS sp_database_servers (
    id                TEXT    PRIMARY KEY,
    node_id           TEXT    NOT NULL DEFAULT 'local',
    engine            TEXT    NOT NULL,
    version           TEXT    NOT NULL DEFAULT '',
    listen            TEXT    NOT NULL DEFAULT '',
    management_mode   TEXT    NOT NULL,
    app_id            TEXT    NOT NULL DEFAULT '',
    admin_secret_ref  TEXT    NOT NULL DEFAULT '',
    monitor_secret_ref TEXT   NOT NULL DEFAULT '',
    capabilities_json TEXT    NOT NULL DEFAULT '[]',
    state             TEXT    NOT NULL DEFAULT 'unknown',
    created_at        INTEGER NOT NULL,
    last_ok_at        INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS sp_database_servers_node_engine
    ON sp_database_servers(node_id, engine);

CREATE TABLE IF NOT EXISTS sp_databases (
    id         TEXT    PRIMARY KEY,
    server_id  TEXT    NOT NULL,
    name       TEXT    NOT NULL,
    charset    TEXT    NOT NULL DEFAULT '',
    state      TEXT    NOT NULL DEFAULT 'ready',
    size_bytes INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    FOREIGN KEY (server_id) REFERENCES sp_database_servers(id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX IF NOT EXISTS sp_databases_server_name
    ON sp_databases(server_id, name);
