-- 0002_sites: the agent-side site store.
--
-- P3a starts the node database from scratch (dev: an empty state/node.db, no
-- import of panel rows). The three tables below are the node's own copy of the
-- site model: sp_sites is the current row, sp_site_versions its immutable
-- change history and sp_site_trash the 30-day recovery shelf. Shapes follow
-- docs/design/M3-S2.md §3 and docs/design/agent-api.md §7.6/§9.3.
--
-- Two version columns, two meanings:
--   version          - the configuration version (API `config_version`); it
--                      moves only when a rendered configuration commits.
--   resource_version - the concurrency version (API `version`, the number in
--                      `etag`); it moves on every successful write, including
--                      metadata-only ones. Importing existing rows would set
--                      it to 1 and never reuse the config version.
--
-- No foreign keys: the panel DB is a separate file and a separate owner, so a
-- REFERENCES clause could not be enforced here. The node never joins across
-- databases and a version row is written in the same transaction as its site.
--
-- This file must stay compatible with splitStatements: no triggers and no
-- embedded semicolons outside statements. Timestamps are INTEGER unix
-- milliseconds, like the panel's sp_sites rows, so a later import copies them
-- unchanged.

CREATE TABLE IF NOT EXISTS sp_sites (
    id               TEXT    PRIMARY KEY,
    name             TEXT    NOT NULL,
    domains          TEXT    NOT NULL DEFAULT '[]',    -- JSON array, primary first
    root             TEXT    NOT NULL,
    runtime          TEXT    NOT NULL DEFAULT 'static',
    listen_port      INTEGER NOT NULL DEFAULT 80,
    version          INTEGER NOT NULL DEFAULT 1,       -- config_version
    resource_version INTEGER NOT NULL DEFAULT 1,       -- API version / etag
    template         TEXT    NOT NULL DEFAULT 'static',
    template_version INTEGER NOT NULL DEFAULT 1,
    tls              INTEGER NOT NULL DEFAULT 0,
    force_https      INTEGER NOT NULL DEFAULT 0,
    hsts             INTEGER NOT NULL DEFAULT 0,
    php_version      TEXT    NOT NULL DEFAULT '',
    upstream         TEXT    NOT NULL DEFAULT '',
    category         TEXT    NOT NULL DEFAULT '默认分类',
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL
);

-- The list page sorts by id (the API contract), and the panel's dashboard
-- sorts by recency and filters by category; both are covered by an index.
CREATE INDEX IF NOT EXISTS idx_sp_sites_created ON sp_sites(created_at);
CREATE INDEX IF NOT EXISTS idx_sp_sites_category ON sp_sites(category);

-- sp_site_versions: every rendered configuration the site ever had, with the
-- state it ended in (pending, current, superseded, rolled_back, trashed,
-- missing, failed). A version is immutable once written: a rollback creates a
-- new version, it never rewrites an old one. The version number is per site
-- and strictly increasing, so "version 3" always means the same bytes.
CREATE TABLE IF NOT EXISTS sp_site_versions (
    site_id          TEXT    NOT NULL,
    version          INTEGER NOT NULL,
    status           TEXT    NOT NULL,
    template         TEXT    NOT NULL,
    template_version INTEGER NOT NULL,
    conf             TEXT    NOT NULL,                 -- rendered conf, <=64KB
    sha256           TEXT    NOT NULL,
    base_version     INTEGER NOT NULL DEFAULT 0,
    actor            TEXT    NOT NULL,
    tool             TEXT    NOT NULL,
    approval_id      TEXT,
    note             TEXT,
    created_at       INTEGER NOT NULL,
    committed_at     INTEGER,
    PRIMARY KEY (site_id, version)
) WITHOUT ROWID;

-- One current version per site, enforced by the database rather than by the
-- writer: a second "current" row is the state the design calls impossible, and
-- a partial unique index is the only thing that survives a process that dies
-- mid-transaction (M3-S2 §3).
CREATE UNIQUE INDEX IF NOT EXISTS sp_site_versions_current
    ON sp_site_versions(site_id) WHERE status = 'current';

CREATE INDEX IF NOT EXISTS idx_sp_site_versions_state
    ON sp_site_versions(site_id, status, version);

-- sp_site_trash: a deleted site's row and configuration, kept so a mis-click
-- can be undone. /www is never touched, and this table is metadata only: the
-- configuration moves to the trash directory on disk under a separate step.
CREATE TABLE IF NOT EXISTS sp_site_trash (
    id          TEXT    PRIMARY KEY,
    site_id     TEXT    NOT NULL,
    site_json   TEXT    NOT NULL,                      -- row snapshot at delete
    conf        TEXT    NOT NULL,
    sha256      TEXT    NOT NULL,
    version     INTEGER NOT NULL,
    deleted_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL,
    restored_at INTEGER,
    actor       TEXT,
    tool        TEXT,
    approval_id TEXT,
    note        TEXT
) WITHOUT ROWID;

-- The only trash query that runs on a timer: "what expired?".
CREATE INDEX IF NOT EXISTS idx_sp_site_trash_expiry
    ON sp_site_trash(expires_at);
