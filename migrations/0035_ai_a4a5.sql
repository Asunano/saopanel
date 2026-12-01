-- 0035_ai_a4a5: project memory, skill switches, AI observability and the
-- daily inspection automation. All tables are owned by the ai module.
--
-- sp_ai_docs is structured memory, not a chat transcript: steps_json is a
-- bounded array of {at,title,result,duration_ms} entries. node_id/site_id are
-- context, never authorization: every tool call still goes through invoke.

CREATE TABLE IF NOT EXISTS sp_ai_docs (
    id           TEXT    PRIMARY KEY,
    node_id      TEXT    NOT NULL DEFAULT '',
    site_id      TEXT    NOT NULL DEFAULT '',
    title        TEXT    NOT NULL,
    goal         TEXT    NOT NULL DEFAULT '',
    steps_json   TEXT    NOT NULL DEFAULT '[]',
    status       TEXT    NOT NULL DEFAULT 'active',
    blockers     TEXT    NOT NULL DEFAULT '',
    conv_id      TEXT    NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS sp_ai_docs_board
    ON sp_ai_docs(status, updated_at DESC);
CREATE INDEX IF NOT EXISTS sp_ai_docs_context
    ON sp_ai_docs(node_id, site_id, updated_at DESC);

-- The five scenarios are code-defined; this table only stores the operator's
-- enable/disable choice so an upgrade can add a scenario without a migration.
CREATE TABLE IF NOT EXISTS sp_ai_skills (
    id         TEXT    PRIMARY KEY,
    enabled    INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0
);

INSERT OR IGNORE INTO sp_ai_skills (id, enabled) VALUES
    ('diagnose', 1),
    ('security', 1),
    ('deploy', 0),
    ('perf', 0),
    ('backup', 0);

-- One row per completed (or terminal) chat turn. started_at/ended_at are unix
-- milliseconds; ttfb_ms is the first text delta, not the HTTP header.
CREATE TABLE IF NOT EXISTS sp_ai_turns (
    id            TEXT    PRIMARY KEY,
    conv_id       TEXT    NOT NULL DEFAULT '',
    model         TEXT    NOT NULL DEFAULT '',
    provider_id   TEXT    NOT NULL DEFAULT '',
    started_at    INTEGER NOT NULL,
    ended_at      INTEGER NOT NULL DEFAULT 0,
    ttfb_ms       INTEGER NOT NULL DEFAULT 0,
    duration_ms   INTEGER NOT NULL DEFAULT 0,
    input_tokens  INTEGER NOT NULL DEFAULT 0,
    output_tokens INTEGER NOT NULL DEFAULT 0,
    total_tokens  INTEGER NOT NULL DEFAULT 0,
    cost_micros   INTEGER NOT NULL DEFAULT 0,
    priced        INTEGER NOT NULL DEFAULT 0,
    tool_calls    INTEGER NOT NULL DEFAULT 0,
    status        TEXT    NOT NULL DEFAULT 'ok',
    error_code    TEXT    NOT NULL DEFAULT '',
    decision      TEXT    NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS sp_ai_turns_recent
    ON sp_ai_turns(started_at DESC);
CREATE INDEX IF NOT EXISTS sp_ai_turns_conv
    ON sp_ai_turns(conv_id, started_at DESC);

CREATE TABLE IF NOT EXISTS sp_ai_tool_calls (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    turn_id     TEXT    NOT NULL,
    conv_id     TEXT    NOT NULL DEFAULT '',
    tool        TEXT    NOT NULL,
    module      TEXT    NOT NULL DEFAULT '',
    risk        TEXT    NOT NULL DEFAULT 'read',
    ok          INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS sp_ai_tool_calls_recent
    ON sp_ai_tool_calls(created_at DESC);
CREATE INDEX IF NOT EXISTS sp_ai_tool_calls_tool
    ON sp_ai_tool_calls(tool, created_at DESC);

-- A single configuration row for the daily read-only inspection.
CREATE TABLE IF NOT EXISTS sp_ai_automation (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    enabled     INTEGER NOT NULL DEFAULT 1,
    hour        INTEGER NOT NULL DEFAULT 8,
    minute      INTEGER NOT NULL DEFAULT 0,
    channel_ids TEXT    NOT NULL DEFAULT '[]',
    last_run_at INTEGER NOT NULL DEFAULT 0,
    last_doc_id TEXT    NOT NULL DEFAULT '',
    updated_at  INTEGER NOT NULL DEFAULT 0
);

INSERT OR IGNORE INTO sp_ai_automation (id) VALUES (1);
