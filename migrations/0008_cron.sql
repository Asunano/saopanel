-- 0008_cron: scheduled tasks (M2-B).
--
-- Two backends, one table. "internal" means the panel's own ticker runs the task
-- as a job, and does not need crond at all. "system" means the host's crond runs
-- it, and the panel only records what it scheduled - which is why next_run_at is
-- advisory for that backend and authoritative for the internal one.
--
-- No log pointer here: a run is a job, and a job's log is job_logs. History is
-- "select from jobs where kind='cron_run' and target=<task id>".

CREATE TABLE IF NOT EXISTS sp_cron_tasks (
    id           TEXT    PRIMARY KEY,
    name         TEXT    NOT NULL DEFAULT '',
    expr         TEXT    NOT NULL,
    command      TEXT    NOT NULL,
    backend      TEXT    NOT NULL DEFAULT 'internal',
    enabled      INTEGER NOT NULL DEFAULT 1,
    -- skip: a run that is still going means this tick is dropped and recorded as
    -- skipped_overlap. allow: start anyway, for tasks that are idempotent.
    overlap      TEXT    NOT NULL DEFAULT 'skip',
    timeout_sec  INTEGER NOT NULL DEFAULT 300,
    next_run_at  INTEGER NOT NULL DEFAULT 0,
    last_run_at  INTEGER NOT NULL DEFAULT 0,
    last_status  TEXT    NOT NULL DEFAULT '',
    last_job_id  TEXT    NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);

-- The ticker's only query: enabled internal tasks that are due.
CREATE INDEX IF NOT EXISTS idx_cron_due ON sp_cron_tasks(enabled, backend, next_run_at);
