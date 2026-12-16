-- 0050_password_resets: self-service password changes, forced rotation and
-- one-time reset tokens for the no-email install base.
--
-- must_change_password is set by an administrator reset (or the root recovery
-- CLI) and cleared when the account owner sets a password of their own. Login
-- still succeeds, but every authenticated endpoint except the session read,
-- logout and the self password change answers 403 until it is cleared.
--
-- Reset tokens are stored as SHA-256 only. The plaintext `spr_...` value is
-- returned once by the issuing administrator; a database dump cannot replay it.
-- Reissuing invalidates earlier unused rows for the same account, and a token
-- is consumed by a single UPDATE ... WHERE used_at = 0 (single use).

ALTER TABLE users ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS password_resets (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash  TEXT    NOT NULL UNIQUE,
    expires_at  INTEGER NOT NULL,
    used_at     INTEGER NOT NULL DEFAULT 0,
    created_by  INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_password_resets_user
    ON password_resets(user_id, used_at, expires_at);
CREATE INDEX IF NOT EXISTS idx_password_resets_expiry
    ON password_resets(expires_at);
