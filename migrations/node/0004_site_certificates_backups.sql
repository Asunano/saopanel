-- 0004_site_certificates_backups: the two site child tables P3a reads.
--
-- sp_site_versions and sp_site_trash landed with 0002_sites.sql; certificates
-- and backups are their own tables because they have their own lifecycle. Both
-- are copies of the panel's tables (panel 0016_site_certificates.sql and
-- 0018_backup_catalog.sql) reshaped for a node that owns exactly one node:
--
--   * node_id is a real column, not the panel's `node TEXT DEFAULT 'local'`.
--     A node has one identity (agent.NodeID) and a default would let a writer
--     forget it; the column is NOT NULL and has no default on purpose.
--   * Timestamps are INTEGER unix milliseconds, like sp_sites, so a later
--     import copies panel rows unchanged.
--   * No foreign keys. sp_sites lives in the same file, but the node never
--     joins across databases and the panel DB is another file; a REFERENCES
--     clause would be enforced only for the agent's own writes while the panel
--     import path is a bulk copy, which is exactly the asymmetry that produces
--     half-valid rows.
--
-- Private key material is never in these tables: it stays in state/certs/ and
-- the file is the secret. Nothing here is readable by a non-owner process.
--
-- This file must stay compatible with splitStatements: no triggers and no
-- embedded semicolons outside statements.

-- sp_site_certificates: one certificate row per site, keyed by site id because
-- a site has at most one live certificate. status carries the ACME state
-- (pending, issued, expiring, expired, failed); not_before/not_after mirror the
-- X.509 validity window so an expired certificate is visible without parsing
-- the PEM. issued_at is when the current certificate was first obtained and
-- renewed_at when it was last replaced, so a renewal does not look like a new
-- certificate.
--
-- There is no resource_version: the only mutable state is the certificate the
-- site holds, and the ETag is derived from updated_at, which the single writer
-- bumps on every change (including the background expired transition).
CREATE TABLE IF NOT EXISTS sp_site_certificates (
    site_id            TEXT    PRIMARY KEY,
    node_id            TEXT    NOT NULL,
    primary_domain     TEXT    NOT NULL,
    domains            TEXT    NOT NULL DEFAULT '[]',   -- JSON array, primary first
    status             TEXT    NOT NULL,
    not_before         INTEGER,                          -- X.509 notBefore, unix ms
    not_after          INTEGER,                          -- X.509 notAfter, unix ms
    serial             TEXT,
    fingerprint_sha256 TEXT,
    last_error         TEXT,
    issued_at          INTEGER,
    renewed_at         INTEGER,
    updated_at         INTEGER NOT NULL
) WITHOUT ROWID;

-- sp_site_backups: the backup catalogue of one site. A row is metadata for an
-- archive under state/backups/<site>/<id>.*; the bytes are never in the DB, and
-- path is the agent-local absolute path the panel may display but never read.
--
-- The four hashes cover four different things and none of them is redundant:
--   sha256         the archive bytes as stored
--   config_sha256  the site conf included in the archive
--   files_sha256   the file tree manifest, so an unchanged tree is skippable
--   site_json      the site row snapshot at backup time
-- state is the backup job's state (pending, running, done, failed, deleted);
-- deleted_at is a soft delete so the row outlives the archive on disk and the
-- panel does not resurrect a listing. job_id is a weak reference to the panel's
-- job, approval_id to the panel's approval: both may name rows the agent never
-- had, which is why neither is a foreign key and why id is minted locally.
CREATE TABLE IF NOT EXISTS sp_site_backups (
    id            TEXT    PRIMARY KEY,
    site_id       TEXT    NOT NULL,
    node_id       TEXT    NOT NULL,                     -- no default: a writer must say it
    state         TEXT    NOT NULL,
    path          TEXT    NOT NULL,
    site_json     TEXT    NOT NULL DEFAULT '{}',        -- site row snapshot
    conf          TEXT    NOT NULL DEFAULT '',          -- rendered conf at backup time
    size_bytes    INTEGER NOT NULL DEFAULT 0,
    sha256        TEXT    NOT NULL DEFAULT '',
    config_sha256 TEXT    NOT NULL DEFAULT '',
    files_sha256  TEXT    NOT NULL DEFAULT '',
    files_count   INTEGER NOT NULL DEFAULT 0,
    db_included   INTEGER NOT NULL DEFAULT 0,
    job_id        TEXT    NOT NULL DEFAULT '',
    message       TEXT    NOT NULL DEFAULT '',
    actor         TEXT    NOT NULL DEFAULT '',
    tool          TEXT    NOT NULL DEFAULT '',
    approval_id   TEXT,
    created_at    INTEGER NOT NULL,
    finished_at   INTEGER,
    deleted_at    INTEGER
) WITHOUT ROWID;

-- Two reads: one site's backups newest first, and the sweeper's "what is still
-- running/failed?" across sites. Both end with created_at, the sort key.
CREATE INDEX IF NOT EXISTS idx_sp_site_backups_site_created
    ON sp_site_backups(site_id, created_at);
CREATE INDEX IF NOT EXISTS idx_sp_site_backups_state_created
    ON sp_site_backups(state, created_at);
