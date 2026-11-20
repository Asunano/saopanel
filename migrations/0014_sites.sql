-- 0014_sites: the site model.
--
-- The file on disk is the source of truth; this table is the index the panel
-- edits. A site owns exactly one rendered file under site-conf, and deleting
-- the row never deletes the web root: /var/www belongs to the operator.
CREATE TABLE IF NOT EXISTS sp_sites (
    id          TEXT    PRIMARY KEY,
    name        TEXT    NOT NULL,
    domains     TEXT    NOT NULL,             -- JSON array, primary first
    root        TEXT    NOT NULL,
    runtime     TEXT    NOT NULL DEFAULT 'static',
    listen_port INTEGER NOT NULL DEFAULT 80,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS sp_sites_created ON sp_sites(created_at);
