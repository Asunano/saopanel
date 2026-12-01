-- 0038_per_user_totp: one TOTP factor and recovery-code set per account.
--
-- 0030 stored a single global row (id=1) plus global recovery codes. The
-- first administrator keeps that enrolment: ciphertext, enabled flag,
-- enabled_at, last-used step and pending marker are copied verbatim, and the
-- old recovery codes are re-owned by the same account. A fresh install with
-- no users only has the empty placeholder row, which is dropped.
--
-- SQLite cannot add a primary key or a foreign key in place, so both tables
-- are rebuilt and renamed. ON DELETE CASCADE ties the factor to the account
-- lifecycle; the auth service also deletes explicitly for older databases.

CREATE TABLE auth_totp_v2 (
    user_id         INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    secret_cipher   TEXT    NOT NULL DEFAULT '',
    enabled         INTEGER NOT NULL DEFAULT 0,
    enabled_at      INTEGER NOT NULL DEFAULT 0,
    last_used_step  INTEGER NOT NULL DEFAULT 0,
    pending_at      INTEGER NOT NULL DEFAULT 0,
    updated_at      INTEGER NOT NULL DEFAULT 0
);

INSERT INTO auth_totp_v2
    (user_id, secret_cipher, enabled, enabled_at, last_used_step, pending_at, updated_at)
SELECT (
        SELECT u.id FROM users u
        ORDER BY CASE WHEN u.role = 'admin' THEN 0 ELSE 1 END, u.id
        LIMIT 1
    ),
    t.secret_cipher, t.enabled, t.enabled_at,
    t.last_used_step, t.pending_at, t.updated_at
FROM auth_totp t
WHERE t.id = 1
  AND EXISTS (SELECT 1 FROM users);

CREATE TABLE auth_recovery_codes_v2 (
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    code_hash  TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    used_at    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, code_hash)
);

INSERT INTO auth_recovery_codes_v2 (user_id, code_hash, created_at, used_at)
SELECT (
        SELECT u.id FROM users u
        ORDER BY CASE WHEN u.role = 'admin' THEN 0 ELSE 1 END, u.id
        LIMIT 1
    ),
    c.code_hash, c.created_at, c.used_at
FROM auth_recovery_codes c
WHERE EXISTS (SELECT 1 FROM users);

CREATE INDEX idx_auth_recovery_codes_user
    ON auth_recovery_codes_v2(user_id, used_at);

DROP TABLE auth_recovery_codes;
DROP TABLE auth_totp;

ALTER TABLE auth_totp_v2 RENAME TO auth_totp;
ALTER TABLE auth_recovery_codes_v2 RENAME TO auth_recovery_codes;
