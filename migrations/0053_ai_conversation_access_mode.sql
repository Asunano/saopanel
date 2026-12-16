-- 0053_ai_conversation_access_mode: per-conversation access mode (read /
-- workspace / full). Existing conversations default to workspace.
ALTER TABLE ai_conversations ADD COLUMN access_mode TEXT NOT NULL DEFAULT 'workspace';
