-- 0018_backup_catalog: the panel's index of local site backups, plus the one
-- job field privileged backup work needs to survive a restart.
--
-- The archive is the artifact; this table is the catalog the UI reads. It never
-- holds file contents. site_json is the row from the moment the backup started,
-- which is what a restore puts back and a clone derives its new site from.
--
-- A backup is created by a job child, so the panel cannot know its final size
-- or digest at INSERT time. state 'creating' is the honest answer until the
-- child has closed the archive and written its sidecar manifest.
CREATE TABLE IF NOT EXISTS sp_site_backups (
    id            TEXT    PRIMARY KEY,
    site_id       TEXT    NOT NULL,
    node          TEXT    NOT NULL DEFAULT 'local',
    state         TEXT    NOT NULL,
    path          TEXT    NOT NULL,
    site_json     TEXT    NOT NULL DEFAULT '{}',
    conf          TEXT    NOT NULL DEFAULT '',
    size_bytes    INTEGER NOT NULL DEFAULT 0,
    sha256        TEXT    NOT NULL DEFAULT '',
    config_sha256 TEXT    NOT NULL DEFAULT '',
    files_sha256  TEXT    NOT NULL DEFAULT '',
    files_count   INTEGER NOT NULL DEFAULT 0,
    db_included   INTEGER NOT NULL DEFAULT 0,
    job_id        TEXT,
    message       TEXT    NOT NULL DEFAULT '',
    actor         TEXT    NOT NULL DEFAULT '',
    tool          TEXT    NOT NULL DEFAULT '',
    approval_id   TEXT,
    created_at    INTEGER NOT NULL,
    finished_at   INTEGER,
    deleted_at    INTEGER
) WITHOUT ROWID;

CREATE INDEX IF NOT EXISTS sp_site_backups_site
    ON sp_site_backups(site_id, created_at DESC);

CREATE INDEX IF NOT EXISTS sp_site_backups_state
    ON sp_site_backups(state, created_at);

-- A site backup job carries a path list and the exact configuration bytes.
-- The row is what a restart or a retry reads, so the spec belongs beside the
-- other persisted job fields. Ordinary jobs keep '{}'.
ALTER TABLE jobs ADD COLUMN spec_json TEXT NOT NULL DEFAULT '{}';

