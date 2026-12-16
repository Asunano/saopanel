-- 0007_appstore: the installed-application ledger of one node.
--
-- This is the node copy of the panel's 0006_appstore.sql. P4b starts the agent
-- database from an empty state and imports no panel rows, so the panel table's
-- shape is copied and nothing is migrated: the first install the agent performs
-- writes the first row here.
--
-- Deliberate differences from the panel table:
--
--   * node_id is the agent's own id. This database belongs to exactly one node,
--     and the repository stamps its id on every write instead of trusting a
--     caller (agent-data-ownership §2.8).
--   * resource_version is the concurrency version the API calls `version` and
--     the number in the ETag (`"app:<id>:<resource_version>"`). The existing
--     column keeps its old meaning: `version` is the application version, which
--     the API calls `app_version` (agent-api §7.6). The two counters are not
--     interchangeable, and no write path ever stores one in the other.
--   * id is PRIMARY KEY NOT NULL, not the panel's bare PRIMARY KEY: SQLite does
--     not imply NOT NULL for a rowid table's primary key, and a NULL id would
--     make "is this app installed" a three-valued question.
--   * the two indexes below. The panel table had none because a panel read it
--     whole; a node reads by state (what was still installing/removing when the
--     process died) and by ownership (every row must belong to this agent).
--
-- No foreign keys: there is no parent row in this database an app row could
-- point at. Manifests and the signed index are files under state/appstore; the
-- version directory is a path in a column, not a table.
--
-- The table is a ledger, not a second source of truth for the filesystem: a row
-- without a directory is what the UI must show as broken, and a directory
-- without a row is a half-finished attempt from a crash. Neither is deleted
-- from here; uninstall removes the row and the installer removes its own tree.
--
-- This file must stay compatible with splitStatements: no triggers and no
-- embedded semicolons outside statements. updated_at is INTEGER unix
-- milliseconds, like every other node table.

CREATE TABLE IF NOT EXISTS sp_appstore_installed (
    id               TEXT    PRIMARY KEY NOT NULL,
    node_id          TEXT    NOT NULL,
    -- the application version (API app_version), never the concurrency version
    version          TEXT    NOT NULL,
    -- the concurrency version (API version, ETag number); a fresh row starts at 1
    resource_version INTEGER NOT NULL DEFAULT 1,
    build            TEXT    NOT NULL,
    version_dir      TEXT    NOT NULL,
    -- not_installed -> installing -> running <-> stopped -> removing -> not_installed
    state            TEXT    NOT NULL,
    unit             TEXT    NOT NULL DEFAULT '',
    -- JSON array of the capability names the app's manifest declared
    caps_json        TEXT    NOT NULL DEFAULT '[]',
    message          TEXT    NOT NULL DEFAULT '',
    updated_at       INTEGER NOT NULL
);

-- The boot pass reads the non-terminal states (installing/removing): a row left
-- there by a process that died has to be found without scanning the table.
CREATE INDEX IF NOT EXISTS idx_sp_appstore_state ON sp_appstore_installed(state);
-- Ownership is stamped, not chosen. The index keeps a node-scoped diagnostic
-- (and the P4e cross-check that every row belongs to this agent) off a scan; the
-- table is small, so the cost of the second index is negligible.
CREATE INDEX IF NOT EXISTS idx_sp_appstore_node ON sp_appstore_installed(node_id);
