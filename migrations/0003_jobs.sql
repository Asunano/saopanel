-- 0003_jobs: the durable job runtime (01 §2.8).
--
-- A row is the queue and the history at once: the dispatcher claims queued
-- rows, the child writes progress, the parent writes the terminal state.
-- attempt counts retries on the same id; job_attempts keeps one record per try
-- so "failed three times" stays visible after the last success.
--
-- Timestamps are unix milliseconds: integers sort, compare and cross the JSON
-- boundary without timezone surprises.

CREATE TABLE IF NOT EXISTS jobs (
    id               TEXT    PRIMARY KEY,
    kind             TEXT    NOT NULL,
    target           TEXT    NOT NULL DEFAULT '',
    dest             TEXT    NOT NULL DEFAULT '',
    node             TEXT    NOT NULL DEFAULT 'local',
    status           TEXT    NOT NULL,
    priority         INTEGER NOT NULL DEFAULT 1,
    idempotency_key  TEXT    NOT NULL DEFAULT '',
    attempt          INTEGER NOT NULL DEFAULT 1,
    isolation        TEXT    NOT NULL DEFAULT '',
    progress         INTEGER NOT NULL DEFAULT 0,
    message          TEXT    NOT NULL DEFAULT '',
    exit_code        INTEGER,
    log_path         TEXT    NOT NULL DEFAULT '',
    scope            TEXT    NOT NULL DEFAULT '',
    pid              INTEGER NOT NULL DEFAULT 0,
    runtime_max      INTEGER NOT NULL DEFAULT 0,
    probe_sec        INTEGER NOT NULL DEFAULT 0,
    cancel_requested INTEGER NOT NULL DEFAULT 0,
    created_at       INTEGER NOT NULL,
    started_at       INTEGER NOT NULL DEFAULT 0,
    finished_at      INTEGER NOT NULL DEFAULT 0
);

-- The dispatcher's only query: queued rows in priority order.
CREATE INDEX IF NOT EXISTS idx_jobs_queue ON jobs(status, priority DESC, created_at);
-- Idempotency lookup is by key inside a 24h window.
CREATE INDEX IF NOT EXISTS idx_jobs_idem ON jobs(idempotency_key, created_at);
-- The jobs page lists newest first.
CREATE INDEX IF NOT EXISTS idx_jobs_recent ON jobs(created_at DESC);

CREATE TABLE IF NOT EXISTS job_attempts (
    job_id      TEXT    NOT NULL,
    attempt     INTEGER NOT NULL,
    status      TEXT    NOT NULL,
    exit_code   INTEGER,
    message     TEXT    NOT NULL DEFAULT '',
    started_at  INTEGER NOT NULL DEFAULT 0,
    finished_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (job_id, attempt)
);
