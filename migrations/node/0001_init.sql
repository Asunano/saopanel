-- 0001_init: agent-side P1 infrastructure (audit_logs, approval_consumed,
-- idempotency_keys). Panel migrations stay in ../; this database is separate
-- (state/node.db) and has its own schema_migrations, so numbers start at 0001.
--
-- P1 lands DDL only: no writer, no rows, no hash chain yet. Shapes follow
-- docs/design/agent-api.md §4.6.1/§6.1 and
-- docs/design/agent-data-ownership.md §2.7.3/§2.7.5.
--
-- This file must stay compatible with splitStatements: no triggers, no
-- embedded semicolons. audit_logs.ts is TEXT (RFC3339 UTC), like the panel
-- chain; approval/idempotency deadlines are INTEGER unix milliseconds.
--
-- audit_logs: the node's own hash chain. The panel has a same-named table with
-- its own chain; the two never share rows. node_id/client_id are added here
-- because an agent may be moved between panels during its life.
CREATE TABLE IF NOT EXISTS audit_logs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    ts          TEXT NOT NULL,
    actor       TEXT NOT NULL DEFAULT '',
    client_id   TEXT NOT NULL DEFAULT '',
    node_id     TEXT NOT NULL DEFAULT '',
    event       TEXT NOT NULL,
    target      TEXT NOT NULL DEFAULT '',
    detail_json TEXT NOT NULL DEFAULT '{}',
    prev_hash   TEXT NOT NULL DEFAULT '',
    hash        TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_audit_logs_ts ON audit_logs(ts);
CREATE INDEX IF NOT EXISTS idx_audit_logs_event ON audit_logs(event, ts);
CREATE INDEX IF NOT EXISTS idx_audit_logs_client ON audit_logs(client_id, ts);

-- approval_consumed: local replay protection for approval tokens. The panel's
-- approvals table is the decision record and is never copied here. The
-- composite primary key is (client_id, jti): the same jti from different
-- panels is legal, a repeat from the same client is approval_replayed.
CREATE TABLE IF NOT EXISTS approval_consumed (
    jti         TEXT NOT NULL,
    approval_id TEXT NOT NULL,
    client_id   TEXT NOT NULL,
    node_id     TEXT NOT NULL,
    tool        TEXT NOT NULL,
    args_hash   TEXT NOT NULL,
    consumed_at INTEGER NOT NULL,
    exp         INTEGER NOT NULL,
    PRIMARY KEY (client_id, jti)
);

CREATE INDEX IF NOT EXISTS approval_consumed_exp ON approval_consumed(exp);

-- idempotency_keys: idempotency belongs here, not on jobs: it covers
-- non-job creates, stores the original response, and has a 24h TTL while jobs
-- are history. The scope includes node_id and client_id so two panels cannot
-- swallow each other's retries. request_target is the normalised path+query.
CREATE TABLE IF NOT EXISTS idempotency_keys (
    node_id         TEXT NOT NULL,
    client_id       TEXT NOT NULL,
    method          TEXT NOT NULL,
    request_target  TEXT NOT NULL,
    idempotency_key TEXT NOT NULL,
    body_sha256     TEXT NOT NULL,
    request_id      TEXT NOT NULL,
    status_code     INTEGER NOT NULL,
    response_body   TEXT,
    job_id          TEXT,
    created_at      INTEGER NOT NULL,
    expires_at      INTEGER NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idempotency_keys_scope
    ON idempotency_keys(node_id, client_id, method, request_target, idempotency_key);
CREATE INDEX IF NOT EXISTS idempotency_keys_exp ON idempotency_keys(expires_at);
