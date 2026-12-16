-- 0003_site_audit: the two audit columns P2 left behind.
--
-- 0001_init.sql landed audit_logs with the P1 shape (ts, actor, client_id,
-- node_id, event, target, detail_json, prev_hash, hash). P2 wrote the audit
-- chain for the file surface and needed two more facts per row that never got
-- a column:
--
--   approval_jti  the jti of the approval token a write consumed, or '' for a
--                 read and for a write that needed no approval. This is the only
--                 link from the chain back to the local approval_consumed row;
--                 approval_id alone cannot prove which token was used, because
--                 one approval may be retried with a new jti.
--   request_id    the X-Request-Id the client sent (or the agent minted), so a
--                 panel-side trace can be joined to one chain row without
--                 guessing by timestamp.
--
-- Both are TEXT NOT NULL DEFAULT '' so the rows P2 already wrote stay valid
-- without a backfill: an empty string means "the writer did not know", which is
-- true for them, and it is not NULL because every reader compares strings.
--
-- (client_id, node_id, approval_jti) is the lookup "was this approval used on
-- this node?" — the cross-check an audit reader does when reconciling the chain
-- against approval_consumed. It is a plain non-unique index, created last so a
-- database that already has the columns by hand still gets the index.
--
-- This file must stay compatible with splitStatements: no triggers and no
-- embedded semicolons outside statements.

ALTER TABLE audit_logs ADD COLUMN approval_jti TEXT NOT NULL DEFAULT '';
ALTER TABLE audit_logs ADD COLUMN request_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_audit_logs_approval
    ON audit_logs(client_id, node_id, approval_jti);
