-- 0005_ai_providers: BYOK credentials for the assistant (08 §6 ①).
--
-- The key is never stored, only its ciphertext: key_cipher is
-- base64(nonce||AES-256-GCM(plaintext)) under <data_dir>/ai/master.key (0600),
-- and key_last4 exists so the UI can render "sk-****1234" without decrypting.
-- Two rows naming the same endpoint+model are the same provider: re-saving
-- replaces it instead of stacking duplicates.
--
-- A keyless provider (Ollama) keeps key_cipher empty and key_last4 empty.

CREATE TABLE IF NOT EXISTS ai_providers (
    id          TEXT    PRIMARY KEY,
    kind        TEXT    NOT NULL,
    base_url    TEXT    NOT NULL,
    model       TEXT    NOT NULL,
    key_cipher  TEXT    NOT NULL DEFAULT '',
    key_last4   TEXT    NOT NULL DEFAULT '',
    enabled     INTEGER NOT NULL DEFAULT 1,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_ai_providers_endpoint
    ON ai_providers(kind, base_url, model);
