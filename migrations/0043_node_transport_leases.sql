-- 0043_node_transport_leases: node routing metadata and the multi-panel
-- single-writer lease (P8-4).
--
-- Source of truth: docs/plan/20-P8-跨主机多节点.md §3.2, §4 (P8-4) and §5.
-- Every column is additive and every default preserves the single-host
-- behaviour of a pre-P8 row:
--   api_transport='loopback'  panel BFF still calls the agent on 127.0.0.1
--   entry_mode='relay'        the master panel stays the user entry
--   writer_epoch=0, writer_panel_id NULL  no panel has claimed a write lease
--
-- Naming: nodes.transport (0041) is the legacy "how requests reach the agent"
-- enum (direct|forward|tunnel) and keeps that meaning. api_transport is the
-- explicit P8 data-plane choice (loopback|tunnel|mtls). They are not aliases:
-- a node may enter through relay while its agent data plane runs mTLS.
--
-- No foreign key from node_writer_leases to nodes: 0041 deliberately has no
-- FKs either, because node_id is a logical string that may point at another
-- database file and SQLite FKs do not span files.
--
-- No extra index: node_id is the primary key and every lease read, renew,
-- release and force looks up exactly one node. An expires_at sweep index would
-- be dead weight until a sweeper query exists; the expired-takeover check is
-- part of the single-node lookup.
--
-- No migrations/node/0043: the agent database owns audit and idempotency rows,
-- not panel coordination. A writer lease belongs to the panel that can reach
-- the node, the agent never reads it, and a copy in state/node.db could not be
-- kept consistent across panels (the reason 0041's node tables are panel-side).

ALTER TABLE nodes ADD COLUMN api_transport TEXT NOT NULL DEFAULT 'loopback';
ALTER TABLE nodes ADD COLUMN api_cert_sha256 TEXT;
ALTER TABLE nodes ADD COLUMN api_cert_not_after INTEGER;
ALTER TABLE nodes ADD COLUMN entry_mode TEXT NOT NULL DEFAULT 'relay';
ALTER TABLE nodes ADD COLUMN public_url TEXT;
ALTER TABLE nodes ADD COLUMN control_panel_id TEXT;
ALTER TABLE nodes ADD COLUMN writer_panel_id TEXT;
ALTER TABLE nodes ADD COLUMN writer_epoch INTEGER NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS node_writer_leases (
    node_id         TEXT    PRIMARY KEY,
    holder_panel_id TEXT    NOT NULL,
    epoch           INTEGER NOT NULL,
    expires_at      INTEGER NOT NULL
);
-- api_transport:     loopback | tunnel | mtls  (data plane, panel -> agent)
-- entry_mode:        relay | direct            (user entry, browser -> panel)
-- public_url:        the secondary panel's public entry when entry_mode=direct;
--                    empty for relay nodes and for pre-P8 rows.
-- control_panel_id:  the panel the agent's single control anchor connects to;
--                    empty means "derive from entry_mode" for pre-P8 rows.
-- writer_panel_id:   mirrored copy of node_writer_leases.holder_panel_id so a
--                    list view needs no join; empty means no current holder.
-- writer_epoch:      monotonic per node and never reused. A release clears
--                    writer_panel_id but keeps this value, so the next acquire
--                    starts at epoch+1 instead of resurrecting an old epoch.
-- expires_at:        Unix seconds in UTC; a lease is live while now < expires_at.
