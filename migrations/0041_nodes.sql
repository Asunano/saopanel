-- 0041_nodes: panel-side node identity (P1).
--
-- Source of truth for the shape: docs/design/node-identity-enrollment.md §4.2
-- and docs/design/agent-data-ownership.md §2.9. P1 lands the tables only; no
-- old data is migrated (dev-stage policy, agent-data-ownership.md §0).
--
-- All timestamps are TEXT (RFC3339 UTC) so a row can be compared lexically and
-- read without a timezone table. No foreign keys: node_id is a string that may
-- point at another database file (agent DB), and SQLite FKs do not span files.
-- panel_settings.home_node_id/home is therefore a logical reference only.
--
-- Why the tables are split this way:
--   nodes.credential_*      = which machine this is (panel verifies, agent shows)
--   node_credentials        = credential history for rotation/retire windows
--   node_enrollments        = one-shot enrollment tokens, hash only
--   panel_client_keys       = which panel may sign JWTs (agent verifies)
--   panel_settings          = panel-wide singletons (home node, compat deadline)

CREATE TABLE IF NOT EXISTS nodes (
    node_id              TEXT    PRIMARY KEY,
    name                 TEXT    NOT NULL,
    hostname             TEXT    NOT NULL DEFAULT '',
    status               TEXT    NOT NULL DEFAULT 'pending',
    mode                 TEXT    NOT NULL DEFAULT 'native',
    transport            TEXT             DEFAULT 'direct',
    os                   TEXT    NOT NULL DEFAULT '',
    arch                 TEXT    NOT NULL DEFAULT '',
    agent_version        TEXT    NOT NULL DEFAULT '',
    protocol_version     INTEGER NOT NULL DEFAULT 0,
    credential_hash      TEXT    NOT NULL DEFAULT '',
    credential_prefix    TEXT    NOT NULL DEFAULT '',
    credential_epoch     INTEGER NOT NULL DEFAULT 0,
    credential_issued_at TEXT,
    enrolled_at          TEXT,
    last_seen            TEXT,
    last_seen_ip         TEXT    NOT NULL DEFAULT '',
    revoked_at           TEXT,
    labels_json          TEXT    NOT NULL DEFAULT '{}',
    created_at           TEXT    NOT NULL,
    updated_at           TEXT    NOT NULL
);
-- status: pending | pending_activation | active | revoked | retired
-- mode:   native | legacy_dual_source | migrating | client  (who owns the data)
-- transport: direct | forward | tunnel  (how requests reach the agent; NULL
--   means "not decided yet", which is why it has no NOT NULL)
-- credential_epoch 0 + empty hash = legacy row registered by the old global
--   token, never enrolled.

-- Partial unique index: one live credential per hash, but the many legacy rows
-- and revoked rows carry '' and must not collide with each other.
CREATE UNIQUE INDEX IF NOT EXISTS nodes_credential_hash
    ON nodes(credential_hash) WHERE credential_hash <> '';

CREATE INDEX IF NOT EXISTS nodes_status ON nodes(status);

-- One-shot enrollment token. Panel stores the SHA-256 of the full token; the
-- plaintext enr_ token is returned once at creation and never persisted.
CREATE TABLE IF NOT EXISTS node_enrollments (
    id           TEXT    PRIMARY KEY,
    token_hash   TEXT    NOT NULL UNIQUE,
    token_prefix TEXT    NOT NULL,
    node_id      TEXT    NOT NULL,
    name         TEXT    NOT NULL DEFAULT '',
    labels_json  TEXT    NOT NULL DEFAULT '{}',
    created_by   TEXT    NOT NULL,
    created_at   TEXT    NOT NULL,
    expires_at   TEXT    NOT NULL,
    used_at      TEXT,
    used_ip      TEXT    NOT NULL DEFAULT '',
    revoked_at   TEXT
);
CREATE INDEX IF NOT EXISTS node_enrollments_node
    ON node_enrollments(node_id, used_at);

-- Credential generations per node: current + pending during rotation + retiring
-- during the overlap window + revoked history. (node_id, epoch) is the key, so
-- a rotation never reuses an epoch and old tokens cannot be resurrected.
CREATE TABLE IF NOT EXISTS node_credentials (
    node_id         TEXT    NOT NULL,
    epoch           INTEGER NOT NULL,
    credential_hash TEXT    NOT NULL,
    status          TEXT    NOT NULL DEFAULT 'current',
    issued_at       TEXT    NOT NULL,
    not_after       TEXT,
    revoked_at      TEXT,
    PRIMARY KEY (node_id, epoch)
);
-- status: current | pending | retiring | revoked
CREATE UNIQUE INDEX IF NOT EXISTS node_credentials_hash
    ON node_credentials(credential_hash);

-- Trust anchor for panel -> agent JWTs (agent keeps its own copy as
-- client_keys). Deliberately separate from nodes: revoking a panel and
-- revoking a machine have different blast radii.
CREATE TABLE IF NOT EXISTS panel_client_keys (
    client_id    TEXT    PRIMARY KEY,
    name         TEXT    NOT NULL DEFAULT '',
    kind         TEXT    NOT NULL DEFAULT 'panel',
    kid          TEXT    NOT NULL DEFAULT '',
    public_key   TEXT    NOT NULL DEFAULT '',
    scopes_json  TEXT    NOT NULL DEFAULT '[]',
    node_ids_json TEXT   NOT NULL DEFAULT '[]',
    enabled      INTEGER NOT NULL DEFAULT 1,
    key_epoch    INTEGER NOT NULL DEFAULT 1,
    created_at   TEXT    NOT NULL,
    revoked_at   TEXT,
    last_used_at TEXT
);
-- kind: panel | app | cli
-- node_ids_json '[]' means "all nodes"

-- Single-row table: the CHECK on id makes a second settings row impossible, and
-- the ignored INSERT below guarantees callers can always read id=1.
CREATE TABLE IF NOT EXISTS panel_settings (
    id                        INTEGER PRIMARY KEY CHECK (id = 1),
    home_node_id              TEXT    NOT NULL DEFAULT '',
    default_client_id         TEXT    NOT NULL DEFAULT '',
    legacy_global_token_until TEXT,
    updated_at                TEXT    NOT NULL
);

INSERT OR IGNORE INTO panel_settings (id, updated_at)
    VALUES (1, strftime('%Y-%m-%dT%H:%M:%SZ', 'now'));
