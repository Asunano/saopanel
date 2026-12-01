-- 0037_rbac_api_keys: multi-user roles and script API keys (v1.x).
--
-- The single administrator created by 0002 keeps role='admin'. No password or
-- TOTP row is touched; the new columns only widen the row. scopes_json is a
-- JSON array of extra scopes ("destructive"); the role is the primary gate.
--
-- API keys are stored as a SHA-256 hash plus a short display prefix. The
-- plaintext pk_ token is returned exactly once, at creation, and never stored.

ALTER TABLE users ADD COLUMN scopes_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE users ADD COLUMN disabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0;

UPDATE users SET updated_at = created_at WHERE updated_at = 0;

CREATE TABLE IF NOT EXISTS sp_api_keys (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    name         TEXT    NOT NULL,
    prefix       TEXT    NOT NULL,
    hash         TEXT    NOT NULL UNIQUE,
    role         TEXT    NOT NULL DEFAULT 'viewer',
    scopes_json  TEXT    NOT NULL DEFAULT '[]',
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL DEFAULT 0,
    expires_at   INTEGER NOT NULL DEFAULT 0,
    revoked_at   INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_api_keys_prefix ON sp_api_keys(prefix);
CREATE INDEX IF NOT EXISTS idx_api_keys_revoked ON sp_api_keys(revoked_at);
