-- 0006_jobs: the agent-side job queue and its history.
--
-- P4a starts the node database from scratch (an empty state/node.db, no import
-- of panel rows). The three tables copy the panel's 0003_jobs/0007_job_logs
-- shape with four deliberate differences:
--
--   * jobs.node_id replaces the panel's node DEFAULT 'local'. This database
--     belongs to exactly one agent, and the repository stamps its own id on
--     every row; the column is not the caller's to choose.
--   * status gains 'interrupted': a process that died with the agent is no
--     longer "running" forever, and the startup pass says so explicitly.
--   * jobs.result_json stores the small final result beside spec_json, so a
--     finished job is readable without replaying its log.
--   * log_bytes/log_truncated/first_seq stay on the jobs row (not a separate
--     state table): they are read with every log page and written with every
--     append, so they belong beside the row that already names the job.
--     first_seq is where the retained window starts, so after trimming a
--     reader asking for after_seq=0 is told the truth instead of believing the
--     log begins at seq 1.
--
-- No foreign keys: the panel DB is another file with another owner, so a
-- REFERENCES clause across databases could never be enforced here. Within this
-- database job_attempts/job_logs are children of jobs, and the repository
-- deletes them in the same transaction as the parent (Retain) rather than
-- relying on a cascade.
--
-- This file must stay compatible with splitStatements: no triggers and no
-- embedded semicolons outside statements. Timestamps are INTEGER unix
-- milliseconds, like every other node table.

CREATE TABLE IF NOT EXISTS jobs (
    id               TEXT    PRIMARY KEY NOT NULL,
    node_id          TEXT    NOT NULL,
    kind             TEXT    NOT NULL,
    target           TEXT    NOT NULL DEFAULT '',
    dest             TEXT    NOT NULL DEFAULT '',
    status           TEXT    NOT NULL,
    priority         INTEGER NOT NULL DEFAULT 1,
    idempotency_key  TEXT    NOT NULL DEFAULT '',
    attempt          INTEGER NOT NULL DEFAULT 0,
    progress         INTEGER NOT NULL DEFAULT 0,
    message          TEXT    NOT NULL DEFAULT '',
    exit_code        INTEGER,
    cancel_requested INTEGER NOT NULL DEFAULT 0,
    spec_json        TEXT    NOT NULL DEFAULT '{}',
    result_json      TEXT    NOT NULL DEFAULT '',
    runtime_max      INTEGER NOT NULL DEFAULT 0,
    log_bytes        INTEGER NOT NULL DEFAULT 0,
    log_truncated    INTEGER NOT NULL DEFAULT 0,
    first_seq        INTEGER NOT NULL DEFAULT 0,
    created_at       INTEGER NOT NULL,
    started_at       INTEGER NOT NULL DEFAULT 0,
    finished_at      INTEGER NOT NULL DEFAULT 0
);

-- The dispatcher's only query: queued rows in priority order, oldest first at
-- the same priority. SQLite records the DESC term and can scan the index in
-- exactly that order.
CREATE INDEX IF NOT EXISTS idx_jobs_queue ON jobs(status, priority DESC, created_at);
-- The jobs page lists newest first.
CREATE INDEX IF NOT EXISTS idx_jobs_recent ON jobs(created_at DESC);
-- Idempotency is an audit trail here, not a uniqueness constraint: the
-- authoritative key lives in idempotency_keys (agent-data-ownership §2.7.5).
CREATE INDEX IF NOT EXISTS idx_jobs_idem ON jobs(idempotency_key, created_at);
-- A node-scoped list uses the ownership column together with recency.
CREATE INDEX IF NOT EXISTS idx_jobs_node ON jobs(node_id, created_at);

-- job_attempts: one row per try, so "failed three times, then succeeded" stays
-- visible after the job row only remembers the final state. attempt is the
-- number jobs.attempt held during that try.
CREATE TABLE IF NOT EXISTS job_attempts (
    job_id      TEXT    NOT NULL,
    attempt     INTEGER NOT NULL,
    status      TEXT    NOT NULL,
    exit_code   INTEGER,
    message     TEXT    NOT NULL DEFAULT '',
    started_at  INTEGER NOT NULL DEFAULT 0,
    finished_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (job_id, attempt)
) WITHOUT ROWID;

-- job_logs: one row per line, sequence numbers per job. A table rather than a
-- file because the log must be readable while the job writes it, pageable by
-- seq without seeking, and trimmable from the front. Old rows are deleted by
-- the append path; jobs.first_seq records where the retained window starts.
CREATE TABLE IF NOT EXISTS job_logs (
    job_id TEXT    NOT NULL,
    seq    INTEGER NOT NULL,
    ts     INTEGER NOT NULL,
    level  TEXT    NOT NULL DEFAULT 'info',
    stream TEXT    NOT NULL DEFAULT 'stdout',
    line   TEXT    NOT NULL,
    PRIMARY KEY (job_id, seq)
) WITHOUT ROWID;
