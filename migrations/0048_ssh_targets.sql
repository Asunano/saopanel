-- 0048_ssh_targets: administrator-owned external SSH endpoints (P9-4).
--
-- A target is not a node: it has no agent and no tunnel, so the panel dials it
-- over the network with golang.org/x/crypto/ssh. The credential is sealed with
-- AES-256-GCM before it reaches this table; secret_cipher is the only column
-- that ever holds it, and it is bound to the row id through the AEAD's
-- associated data. There is no plaintext password/private-key column.
--
-- known_hosts stores the OpenSSH line the operator confirmed. An empty value
-- means "not confirmed yet": the terminal refuses to connect until a probe has
-- shown the fingerprint and the operator accepted it. proxy_jump is another
-- ssh_targets.id (one level is typical; the dialer follows a chain with a
-- depth limit and a cycle check).
--
-- Timestamps are TEXT RFC3339 UTC, like every other panel table.
CREATE TABLE IF NOT EXISTS ssh_targets (
    id            TEXT PRIMARY KEY,
    name          TEXT NOT NULL,
    host          TEXT NOT NULL,
    port          INTEGER NOT NULL DEFAULT 22,
    user_name     TEXT NOT NULL,
    auth_type     TEXT NOT NULL,
    secret_cipher TEXT NOT NULL,
    known_hosts   TEXT NOT NULL DEFAULT '',
    proxy_jump    TEXT NOT NULL DEFAULT '',
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL,
    last_used_at  TEXT
);
-- auth_type: password | key
CREATE UNIQUE INDEX IF NOT EXISTS ssh_targets_name ON ssh_targets(name);
CREATE INDEX IF NOT EXISTS ssh_targets_proxy_jump ON ssh_targets(proxy_jump);
