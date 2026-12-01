-- 0031_auth_session_public_id: non-secret, stable session identifiers.
--
-- Sessions were keyed only by token_hash. That hash is derived from the
-- HttpOnly cookie and must never leave the server, so the settings page needs
-- an opaque id for "kick this device". Existing rows receive a random id
-- before the unique index is created.

ALTER TABLE sessions ADD COLUMN public_id TEXT NOT NULL DEFAULT '';

UPDATE sessions
   SET public_id = lower(hex(randomblob(16)))
 WHERE public_id = '';

CREATE UNIQUE INDEX IF NOT EXISTS idx_sessions_public_id ON sessions(public_id);
