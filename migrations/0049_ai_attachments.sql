-- 0049_ai_attachments: chat attachments and the AI skill runtime state.
--
-- P9-6 (docs/plan/21 §3.7.5). The panel owns the metadata row; the file bytes
-- stay on the node named by node_id, under
-- <agent-root>/state/ai/attachments/<session_id>/<id>/original.bin. storage_path
-- is the absolute path the agent returned at init, so AI file tools can read the
-- attachment without the panel guessing the node's install root.
--
-- status is 'uploading' until the agent's complete call returns the verified
-- hash, then 'ready'. expires_at (unix milliseconds) is the retention deadline;
-- the module's sweep deletes the agent directory and the row.
--
-- The attachment is pinned to the node it was uploaded to: a later turn on a
-- different node is refused rather than silently reading a path that does not
-- exist there.

CREATE TABLE IF NOT EXISTS ai_attachments (
    id           TEXT    PRIMARY KEY,
    session_id   TEXT    NOT NULL,
    node_id      TEXT    NOT NULL,
    filename     TEXT    NOT NULL,
    mime         TEXT    NOT NULL DEFAULT '',
    size         INTEGER NOT NULL DEFAULT 0,
    sha256       TEXT    NOT NULL DEFAULT '',
    storage_path TEXT    NOT NULL DEFAULT '',
    status       TEXT    NOT NULL DEFAULT 'uploading',
    upload_id    TEXT    NOT NULL DEFAULT '',
    created_by   TEXT    NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS ai_attachments_session
    ON ai_attachments(session_id, created_at);
CREATE INDEX IF NOT EXISTS ai_attachments_expiry
    ON ai_attachments(expires_at);

-- Skill runtime state for the skills page: "最近调用/失败" (plan §3.7.4). It is a
-- separate table, not extra columns on sp_ai_skills: the switches are
-- configuration and these counters are telemetry, and a telemetry write must not
-- ever contend with the operator's save. The definitions' defaults still live in
-- code, so this table can be empty on a fresh install.
CREATE TABLE IF NOT EXISTS sp_ai_skill_stats (
    id              TEXT    PRIMARY KEY,
    call_count      INTEGER NOT NULL DEFAULT 0,
    failure_count   INTEGER NOT NULL DEFAULT 0,
    last_call_at    INTEGER NOT NULL DEFAULT 0,
    last_ok_at      INTEGER NOT NULL DEFAULT 0,
    last_failure_at INTEGER NOT NULL DEFAULT 0,
    last_error      TEXT    NOT NULL DEFAULT '',
    updated_at      INTEGER NOT NULL DEFAULT 0
);
