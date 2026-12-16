-- 0008_cron: the agent-side scheduled tasks (P4c).
--
-- This is the node copy of the panel's sp_cron_tasks as it exists after
-- 0008_cron, 0010_cron_catch_up, 0011_cron_boot, 0012_cron_run_as and
-- 0032_cron_task_types (P4 plan §3.5). P4c starts the agent database from an
-- empty state and imports no panel rows, so the panel table's shape is merged
-- into one CREATE TABLE and nothing is migrated: the first task the agent
-- creates writes the first row here.
--
-- Deliberate differences from the panel table:
--
--   * node_id is the agent's own id. This database belongs to exactly one node,
--     and the repository stamps its id on every write instead of trusting a
--     caller (agent-data-ownership §2.8).
--   * resource_version is the concurrency version the API calls `version` and
--     the number in the ETag (`"cron:<id>:<resource_version>"`). Cron has no
--     historical business version column, so this is the only version counter.
--     Only a human edit (create/update/delete/enable/disable) moves it; the
--     scheduler's last_run_at/last_status/last_job_id/last_boot_id/next_run_at
--     writes must not, or every tick would invalidate every cached ETag.
--   * id is PRIMARY KEY NOT NULL, not the panel's bare PRIMARY KEY: SQLite does
--     not imply NOT NULL for a rowid table's primary key, and a NULL id cannot
--     be addressed by the API or named in an ETag.
--   * command/type/params are kept from the panel: a shell task carries argv,
--     the other types carry their payload in params and leave command empty.
--     The repository stores them verbatim; the closed set of types belongs to
--     internal/cron, not to this schema.
--   * catch_up/last_boot_id/run_as are kept from the panel migrations: a missed
--     window is recorded rather than replayed, @reboot means once per boot (not
--     once per agent start), and a task runs as the unprivileged service user
--     unless a human chose root.
--
-- No foreign keys: there is no parent row in this database a task could point
-- at. A run is an agent job (jobs.kind='cron_run', target=task id), and job
-- history is not a child here; the repository never cascades between them.
--
-- This file must stay compatible with splitStatements: no triggers and no
-- embedded semicolons outside statements. Timestamps are INTEGER unix
-- milliseconds, like every other node table; a zero timestamp means "not set"
-- for the run columns and "no scheduled time" for next_run_at.

CREATE TABLE IF NOT EXISTS sp_cron_tasks (
    id               TEXT    PRIMARY KEY NOT NULL,
    node_id          TEXT    NOT NULL,
    name             TEXT    NOT NULL DEFAULT '',
    expr             TEXT    NOT NULL,
    -- the argv path of a shell task; empty for the other task types
    command          TEXT    NOT NULL DEFAULT '',
    -- shell/backup/url/log: stored verbatim, validated by the scheduler layer
    type             TEXT    NOT NULL DEFAULT 'shell',
    -- JSON object with the payload a non-shell type needs; '{}' for shell
    params           TEXT    NOT NULL DEFAULT '{}',
    -- internal: the agent's own scheduler runs it; system: the host's crond does,
    -- and the agent only records what it scheduled (P4c runs internal only)
    backend          TEXT    NOT NULL DEFAULT 'internal',
    enabled          INTEGER NOT NULL DEFAULT 1,
    -- skip: a run that is still going means this tick is dropped and recorded as
    -- skipped_overlap. allow: start anyway, for tasks that are idempotent.
    overlap          TEXT    NOT NULL DEFAULT 'skip',
    -- a missed window is recorded as missed, not replayed; see the panel's 0010
    catch_up         INTEGER NOT NULL DEFAULT 0,
    timeout_sec      INTEGER NOT NULL DEFAULT 300,
    -- next_run_at is the agent scheduler's fact, never the panel's. Zero means
    -- "not scheduled" (@reboot, a disabled task), and such a row is never due.
    next_run_at      INTEGER NOT NULL DEFAULT 0,
    last_run_at      INTEGER NOT NULL DEFAULT 0,
    last_status      TEXT    NOT NULL DEFAULT '',
    last_job_id      TEXT    NOT NULL DEFAULT '',
    -- the boot that last ran this task, so @reboot does not re-run on a restart
    last_boot_id     TEXT    NOT NULL DEFAULT '',
    -- saopanel unless a human chose root; stored, gated by the API's approval
    run_as           TEXT    NOT NULL DEFAULT 'saopanel',
    resource_version INTEGER NOT NULL DEFAULT 1,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL
);

-- The scheduler's only query: enabled internal tasks that are due, in fire
-- order. node_id leads because every row of this database belongs to the same
-- agent; the ownership column keeps the P4e cross-check off a table scan.
CREATE INDEX IF NOT EXISTS idx_sp_cron_due
    ON sp_cron_tasks(node_id, enabled, backend, next_run_at);
-- The tasks page lists by definition recency (updated_at moves only when a
-- human edit changes the definition, never on a scheduler tick).
CREATE INDEX IF NOT EXISTS idx_sp_cron_updated
    ON sp_cron_tasks(node_id, updated_at);
