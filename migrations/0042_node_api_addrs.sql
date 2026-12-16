-- P5b: persist the agent's self-reported loopback API address so a second
-- panel sharing this database can address the same node after a restart.
-- The hub keeps its in-memory copy first; this table is the durable fallback.
CREATE TABLE IF NOT EXISTS node_api_addrs (
    node_id    TEXT PRIMARY KEY,
    addr       TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
