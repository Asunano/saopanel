-- 0004_approvals: the human-in-the-loop record for write tools (01 §7.2).
--
-- One row per request. A nonce is the bearer token the caller presents when it
-- re-invokes; it is single-use and dies with the row's status:
--
--   pending  → approved | rejected | expired
--   approved → used
--
-- args_hash binds the approval to the exact payload, so an approved "write X"
-- cannot be replayed for "write Y". Timestamps are unix milliseconds.

CREATE TABLE IF NOT EXISTS approvals (
    id          TEXT    PRIMARY KEY,
    nonce       TEXT    NOT NULL UNIQUE,
    tool        TEXT    NOT NULL,
    args_hash   TEXT    NOT NULL,
    risk        TEXT    NOT NULL,
    actor       TEXT    NOT NULL DEFAULT '',
    reason      TEXT    NOT NULL DEFAULT '',
    status      TEXT    NOT NULL,
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL,
    decided_at  INTEGER,
    decided_by  TEXT    NOT NULL DEFAULT '',
    used_at     INTEGER
);

CREATE INDEX IF NOT EXISTS idx_approvals_pending ON approvals(status, expires_at);
CREATE INDEX IF NOT EXISTS idx_approvals_recent  ON approvals(created_at DESC);
