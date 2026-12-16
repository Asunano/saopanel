-- 0047_panel_locks: advisory single-runner locks for background work.
--
-- Two panel processes sharing one database each run their own background
-- loops. Auth/approval/node sweeps are idempotent SQL, but the audit archive
-- and snapshot purge delete shared rows/files and must have one runner per
-- pass. This table is that election: a process inserts its holder with a TTL,
-- or takes over an expired row. The lock is released at the end of the pass.
--
-- It is deliberately not a general lease: there is no fencing token and no
-- renewal. A crash leaves the row until expires_at, which can delay the next
-- archive/purge by at most the TTL. The node write lease remains
-- node_writer_leases; this table never authorises a user write.
CREATE TABLE IF NOT EXISTS panel_locks (
    name       TEXT    PRIMARY KEY,
    holder     TEXT    NOT NULL,
    expires_at INTEGER NOT NULL
);
