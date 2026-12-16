-- 0051_ai_conversation_status: distinguish a live turn draft from a finished
-- transcript. The chat stream writes a partial transcript while the model is
-- answering; a reload can reopen it instead of losing the received text.
ALTER TABLE ai_conversations ADD COLUMN status TEXT NOT NULL DEFAULT 'done';
