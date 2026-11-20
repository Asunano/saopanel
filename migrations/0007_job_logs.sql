-- 0007_job_logs: the job's own log, one row per line (M2-B).
--
-- Why a table and not a file: the log has to be readable while the job is still
-- writing it, pageable by sequence number without seeking, and trimmed from the
-- front when it grows too large. A file gives none of that for free, and the
-- pointer (log_path) we already have models none of it.
--
-- seq is per job and monotonic. first_seq is where the retained window starts,
-- so a reader that asks for after_seq=0 on a trimmed log can be told the truth
-- instead of believing the log begins at line one.

CREATE TABLE IF NOT EXISTS job_logs (
    job_id TEXT    NOT NULL,
    seq    INTEGER NOT NULL,
    ts     INTEGER NOT NULL,
    level  TEXT    NOT NULL DEFAULT 'info',
    stream TEXT    NOT NULL DEFAULT 'stdout',
    line   TEXT    NOT NULL,
    PRIMARY KEY (job_id, seq)
) WITHOUT ROWID;

-- The three counters live on the job row: they are read with every log request
-- and written on every append, and keeping them beside the row that names the
-- job avoids a second lookup on the hot path.
ALTER TABLE jobs ADD COLUMN log_bytes     INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN log_truncated INTEGER NOT NULL DEFAULT 0;
ALTER TABLE jobs ADD COLUMN first_seq     INTEGER NOT NULL DEFAULT 0;
