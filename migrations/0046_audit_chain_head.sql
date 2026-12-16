-- 0046_audit_chain_head: one committed head for the panel audit hash chain.
--
-- Before P8-6 the SQL sink cached the last hash in the process and appended
-- from that cache. With two panels on one DB each process continued its own
-- cached head, so the chain forked. audit_head is the single source of truth:
-- every flush updates this row first (taking SQLite's write lock), reads the
-- committed hash, appends rows, and moves the head in the same transaction.
--
-- Existing databases are backfilled from the last row so a restart continues
-- the chain instead of starting a second one. A database that already forked
-- under a two-panel deployment keeps its old rows; the new writer links to the
-- latest committed hash and the fork is historical evidence, not repaired.
--
-- One row, enforced by the CHECK: an accidental second head would silently
-- split the chain again.
CREATE TABLE IF NOT EXISTS audit_head (
    id         INTEGER PRIMARY KEY CHECK (id = 1),
    hash       TEXT    NOT NULL,
    updated_at TEXT    NOT NULL
);

INSERT INTO audit_head (id, hash, updated_at)
SELECT 1,
       COALESCE((SELECT hash FROM audit_logs ORDER BY id DESC LIMIT 1), ''),
       strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE NOT EXISTS (SELECT 1 FROM audit_head WHERE id = 1);
