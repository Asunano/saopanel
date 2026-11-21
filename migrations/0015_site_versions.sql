-- 0015_site_versions: the site's change history, and the place a deleted
-- site's configuration waits.
--
-- S1 made the file on disk the source of truth and the row its index. S2 adds
-- the missing half: a change is a transaction, and a transaction that failed
-- half way has to be visible afterwards. That needs two things the row alone
-- cannot carry:
--
--   sp_site_versions - every rendered configuration the site ever had, with
--     the state it ended in (pending, current, superseded, rolled_back,
--     trashed, missing, failed). A version is immutable once written; a
--     change that is rolled back becomes a new version, never a rewrite.
--   sp_site_trash    - a deleted site's row and configuration, kept for 30
--     days so a mis-click can be undone. /www is never touched.
--
-- The version number is per site and strictly increasing. A restore allocates
-- a NEW number rather than reviving an old one, so "version 3" always means
-- the same bytes for the whole life of the site.
--
-- At most 20 versions are kept per site. The oldest superseded ones are
-- evicted first; the current version is never evicted.

ALTER TABLE sp_sites ADD COLUMN version          INTEGER NOT NULL DEFAULT 1;
ALTER TABLE sp_sites ADD COLUMN template         TEXT    NOT NULL DEFAULT 'static';
ALTER TABLE sp_sites ADD COLUMN template_version INTEGER NOT NULL DEFAULT 1;

CREATE TABLE IF NOT EXISTS sp_site_versions (
    site_id          TEXT    NOT NULL,
    version          INTEGER NOT NULL,
    status           TEXT    NOT NULL,
    template         TEXT    NOT NULL,
    template_version INTEGER NOT NULL,
    conf             TEXT    NOT NULL,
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
-- code that writes it: a second "current" row is the state the whole design
-- calls impossible, and a constraint is the only thing that survives a
-- process that dies mid-transaction.
CREATE UNIQUE INDEX IF NOT EXISTS sp_site_versions_current
    ON sp_site_versions(site_id) WHERE status = 'current';

CREATE INDEX IF NOT EXISTS sp_site_versions_state
    ON sp_site_versions(site_id, status, version);

CREATE TABLE IF NOT EXISTS sp_site_trash (
    id          TEXT PRIMARY KEY,
    site_id     TEXT NOT NULL,
    site_json   TEXT NOT NULL,
    conf        TEXT NOT NULL,
    sha256      TEXT NOT NULL,
    version     INTEGER NOT NULL,
    deleted_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL,
    restored_at INTEGER,
    actor       TEXT,
    tool        TEXT,
    approval_id TEXT,
    note        TEXT
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS sp_site_trash_expiry
    ON sp_site_trash(expires_at);
