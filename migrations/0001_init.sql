-- 0001_init: M0-1 infrastructure only.
--
-- Business tables (nodes, modules, jobs, approvals, snapshots, audit_logs, ...)
-- are added by the milestones that own them: M0-2 registry, M0-3 nodes,
-- M1 approvals/snapshots/audit. Keeping this file empty of business schema is
-- deliberate — a table that no code writes is worse than no table.

CREATE TABLE IF NOT EXISTS schema_meta (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

INSERT INTO schema_meta (key, value, updated_at)
VALUES ('schema_version', '0001', strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
ON CONFLICT(key) DO UPDATE
SET value = excluded.value, updated_at = excluded.updated_at;
