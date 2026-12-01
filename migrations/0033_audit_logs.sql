-- 0033_audit_logs: hash-chained security trail.
--
-- The chain is written by internal/core/audit's single writer goroutine. ts is
-- fixed-width UTC text so range queries can compare it lexicographically.

CREATE TABLE IF NOT EXISTS audit_logs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    ts          TEXT NOT NULL,
    actor       TEXT NOT NULL DEFAULT '',
    event       TEXT NOT NULL,
    target      TEXT NOT NULL DEFAULT '',
    detail_json TEXT NOT NULL DEFAULT '{}',
    prev_hash   TEXT NOT NULL DEFAULT '',
    hash        TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_audit_logs_ts ON audit_logs(ts);
CREATE INDEX IF NOT EXISTS idx_audit_logs_event ON audit_logs(event, ts);
CREATE INDEX IF NOT EXISTS idx_audit_logs_actor ON audit_logs(actor, ts);
