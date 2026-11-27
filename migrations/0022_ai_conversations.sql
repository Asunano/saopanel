-- 0022_ai_conversations: durable assistant chat history.
--
-- This is the UI transcript, not the model's provider context: items_json is
-- the exact bubble/tool-card list the browser rendered, so reopening a chat
-- does not lose tool arguments or results. The loop's in-memory session is
-- still the execution state; the HTTP layer rehydrates a lost session from the
-- page's text messages on the next turn.
--
-- One operator, one row per session id. items_json is bounded by the API
-- (maxHistoryItems / maxHistoryBytes); created_at is milliseconds.

CREATE TABLE IF NOT EXISTS ai_conversations (
    id          TEXT    PRIMARY KEY,
    title       TEXT    NOT NULL DEFAULT '',
    preview     TEXT    NOT NULL DEFAULT '',
    model       TEXT    NOT NULL DEFAULT '',
    provider    TEXT    NOT NULL DEFAULT '',
    items_json  TEXT    NOT NULL DEFAULT '[]',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_ai_conversations_recent
    ON ai_conversations(updated_at DESC);
