-- P10 T3: the private registries this panel uses. Passwords live only as
-- ciphertext sealed by state/secrets/docker-registry.key (AES-256-GCM, AAD
-- bound to the row id); the API never returns them. Docker Hub is a builtin
-- row with no credential, so the page can explain the default without allowing
-- it to be deleted.
CREATE TABLE IF NOT EXISTS docker_registries (
  id TEXT PRIMARY KEY,
  url TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL DEFAULT '',
  username TEXT NOT NULL DEFAULT '',
  secret_cipher TEXT NOT NULL DEFAULT '',
  is_builtin INTEGER NOT NULL DEFAULT 0,
  created_by TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL DEFAULT '',
  last_used_at TEXT
);

INSERT OR IGNORE INTO docker_registries
  (id, url, name, username, secret_cipher, is_builtin, created_by, created_at, updated_at)
VALUES
  ('docker.io', 'docker.io', 'Docker Hub', '', '', 1, 'system', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');
