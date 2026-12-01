-- 0030_auth_totp: administrator TOTP two-factor authentication.
--
-- The TOTP secret is AES-256-GCM ciphertext. The key is not in this file or
-- in SQLite: it lives in <state>/secrets/auth.key and must be backed up with
-- the database. Recovery codes are stored as SHA-256 hashes; the plaintext is
-- returned exactly once, when the codes are generated.
--
-- last_used_step makes a successful TOTP time step single-use. The UPDATE that
-- claims a step is conditional, so two concurrent logins with the same code
-- cannot both succeed.

CREATE TABLE IF NOT EXISTS auth_totp (
    id              INTEGER PRIMARY KEY CHECK (id = 1),
    secret_cipher   TEXT    NOT NULL DEFAULT '',
    enabled         INTEGER NOT NULL DEFAULT 0,
    enabled_at      INTEGER NOT NULL DEFAULT 0,
    last_used_step  INTEGER NOT NULL DEFAULT 0,
    pending_at      INTEGER NOT NULL DEFAULT 0,
    updated_at      INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS auth_recovery_codes (
    code_hash  TEXT    PRIMARY KEY,
    created_at INTEGER NOT NULL,
    used_at    INTEGER NOT NULL DEFAULT 0
);

-- Restricted sessions may only reach the 2FA setup endpoints. Existing rows
-- are full sessions: they were created before this policy existed.
ALTER TABLE sessions ADD COLUMN restricted INTEGER NOT NULL DEFAULT 0;

INSERT OR IGNORE INTO auth_totp (id) VALUES (1);
