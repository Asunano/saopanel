-- 0005_sites_node_id: the node identity on the site row.
--
-- 0002_sites.sql gave sp_sites the panel's shape, which had no node column: a
-- panel was one installation and "local" was implicit. The agent database
-- belongs to exactly one node, and every write path must state which node owns
-- the row (agent-data-ownership §2.8). The certificate and backup tables got
-- node_id inline in 0004; sp_sites is the last one, and it is an ALTER because
-- 0002 has already shipped to node databases.
--
-- DEFAULT '' keeps rows already on disk valid without a backfill: an empty
-- node_id means "written before the column existed", which is true for them.
-- It is not NULL because every reader compares strings, and a NULL would make
-- the ownership check a three-valued question. New writes always supply the
-- repository's node id; a caller cannot choose one.
--
-- (node_id, created_at) is the index the list path uses once a panel can name
-- a node; created_at keeps the recency order the site list already had. The
-- existing idx_sp_sites_created stays: it still serves a single-node list.
--
-- This file must stay compatible with splitStatements: no triggers and no
-- embedded semicolons outside statements.

ALTER TABLE sp_sites ADD COLUMN node_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_sp_sites_node_created ON sp_sites(node_id, created_at);
