-- 0040_ai_channels: split one "provider" row into a channel (endpoint +
-- credential) and the models behind it.
--
-- Why: a gateway such as https://api.deepseek.com/v1 serves several models
-- behind one key. Storing the key on every (kind, base_url, model) row forced
-- the operator to re-enter it per model and made "fetch the model list and add
-- five of them" impossible. One channel now owns the key; ai_models holds the
-- model names and their per-model knobs.
--
-- ai_providers is left in place and unread: a panel downgraded to the previous
-- binary still finds the rows it wrote. Nothing writes to it after this
-- migration.

CREATE TABLE IF NOT EXISTS ai_channels (
    id          TEXT    PRIMARY KEY,
    name        TEXT    NOT NULL DEFAULT '',
    kind        TEXT    NOT NULL,
    base_url    TEXT    NOT NULL,
    key_cipher  TEXT    NOT NULL DEFAULT '',
    key_last4   TEXT    NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_ai_channels_endpoint
    ON ai_channels(kind, base_url);

CREATE TABLE IF NOT EXISTS ai_models (
    id                 TEXT    PRIMARY KEY,
    channel_id         TEXT    NOT NULL,
    model              TEXT    NOT NULL,
    display_name       TEXT    NOT NULL DEFAULT '',
    enabled            INTEGER NOT NULL DEFAULT 0,
    thinking           TEXT    NOT NULL DEFAULT 'auto',
    reasoning_effort   TEXT    NOT NULL DEFAULT '',
    context_tokens     INTEGER NOT NULL DEFAULT 0,
    max_output_tokens  INTEGER NOT NULL DEFAULT 0,
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_ai_models_channel_model
    ON ai_models(channel_id, model);

CREATE INDEX IF NOT EXISTS idx_ai_models_channel
    ON ai_models(channel_id);

-- One channel per (kind, base_url). The key comes from the first old row that
-- actually stored one; rows without a key are keyless (ollama).
INSERT INTO ai_channels (id, name, kind, base_url, key_cipher, key_last4, created_at, updated_at)
SELECT 'aich_' || lower(hex(randomblob(8))), '', p.kind, p.base_url,
       COALESCE((SELECT x.key_cipher FROM ai_providers x
                  WHERE x.kind = p.kind AND x.base_url = p.base_url AND x.key_cipher <> ''
                  ORDER BY x.created_at LIMIT 1), ''),
       COALESCE((SELECT x.key_last4 FROM ai_providers x
                  WHERE x.kind = p.kind AND x.base_url = p.base_url AND x.key_cipher <> ''
                  ORDER BY x.created_at LIMIT 1), ''),
       MIN(p.created_at), MAX(p.updated_at)
FROM ai_providers p
GROUP BY p.kind, p.base_url;

-- Every old row becomes one model, keeping its enabled flag and knobs. The old
-- schema guaranteed at most one enabled row, so the new one inherits the rule.
INSERT INTO ai_models (id, channel_id, model, display_name, enabled, thinking,
                       reasoning_effort, context_tokens, max_output_tokens,
                       created_at, updated_at)
SELECT 'aim_' || lower(hex(randomblob(8))), c.id, p.model, '', p.enabled,
       p.thinking, p.reasoning_effort, p.context_tokens, p.max_output_tokens,
       p.created_at, p.updated_at
FROM ai_providers p
JOIN ai_channels c ON c.kind = p.kind AND c.base_url = p.base_url;
