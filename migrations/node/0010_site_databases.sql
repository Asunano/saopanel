-- 0010_site_databases: which databases a site uses (P4d-6).
--
-- This is the node copy of the panel's 0027_site_databases. The relationship is
-- a link, not ownership: removing either side removes the binding and leaves
-- the other resource alone. The panel enforced that with two foreign keys; the
-- node table has none (agent-data-ownership §3.3): a site delete and a
-- database-row delete are sequenced by the service layer, and this migration
-- must not cascade a database removal into rows the caller did not name.
--
-- Differences from 0027:
--
--   * node_id is explicit. The agent database belongs to exactly one node
--     (agent-data-ownership §2.8), so every write stamps the repository's id
--     and a caller cannot choose it. It is NOT NULL with no default: an empty
--     node_id must fail rather than silently mean "local".
--   * server_id is stored on the binding. The database row already knows its
--     server, but the binding is what a backup/report reads, and the node may
--     not be able to resolve a database row after it was removed; keeping the
--     server next to the link keeps the answer available. It is a copy, not a
--     second source of truth: sp_databases.server_id is still the authority.
--   * purpose is the per-site note (what this site uses the schema for). It is
--     free-form and never a key.
--
-- The primary key (site_id, database_id) is the panel's: one site can bind a
-- database once, and a repeated bind is ErrExists in the repository rather than
-- a silent second row. There is no resource_version: bindings are child
-- operations and the parent site's If-Match is the concurrency guard
-- (agent-data-ownership §2.8).
--
-- The two indexes serve the two directions the API asks: "which databases does
-- this site use?" is covered by the primary key, while the database side
-- ("which sites use this database?") and the server side (unregister/audit)
-- need their own. node_id leads both because every row of this database has the
-- same node.
--
-- This file must stay compatible with splitStatements: no triggers and no
-- embedded semicolons outside statements. Timestamps are INTEGER unix
-- milliseconds, like every other node table.

CREATE TABLE IF NOT EXISTS sp_site_databases (
    site_id     TEXT    NOT NULL,
    database_id TEXT    NOT NULL,
    node_id     TEXT    NOT NULL,
    server_id   TEXT    NOT NULL,
    -- free-form: what this site uses the schema for; never a key
    purpose     TEXT    NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    PRIMARY KEY (site_id, database_id)
);

-- "which sites use this database?" and the database-delete check.
CREATE INDEX IF NOT EXISTS idx_sp_site_databases_database
    ON sp_site_databases(node_id, database_id);

-- "which bindings belong to this server?" (server unregister, reports).
CREATE INDEX IF NOT EXISTS idx_sp_site_databases_server
    ON sp_site_databases(node_id, server_id);
