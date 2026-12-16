-- 0045_node_relay_host: the independent Host/subdomain a Relay-Panel is served
-- on (P8-4b2b). The master terminates this Host and reverse proxies it to the
-- node's public_url; it is never a path prefix, so the secondary panel keeps
-- its own origin root, SPA base path, cookies and CSRF policy.
--
-- Source of truth: docs/plan/20-P8-跨主机多节点.md §P8-4 and
-- docs/evidence/P8-4b2b-relay-panel.md §2.
--
-- Additive only, no backfill: an existing relay+public_url row predates the
-- Host proxy and stays a Relay-Agent row (no relay_host) until an operator
-- assigns one. public_url alone is not an entry any more because the old
-- /relay/{nodeID}/ path proxy is gone.
--
-- Why the partial unique index: relay_host is optional (NULL or '' means "not
-- a Relay-Panel"), but two nodes sharing one Host would make Host routing
-- ambiguous. SQLite has supported partial indexes since 3.8, so the uniqueness
-- is enforced by the database as well as by the repository check, and the
-- many empty/NULL rows do not collide with each other.
--
-- No agent-DB twin: relay_host describes how a browser reaches a panel, not
-- how a panel reaches an agent; the agent never reads it (0043's reasoning).

ALTER TABLE nodes ADD COLUMN relay_host TEXT;

CREATE UNIQUE INDEX IF NOT EXISTS nodes_relay_host
    ON nodes(relay_host) WHERE relay_host IS NOT NULL AND relay_host <> '';
