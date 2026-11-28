-- 0023_ai_model_settings: per-model request controls for the assistant.
--
-- thinking: auto (provider default), on, or off. reasoning_effort is sent only
-- when the model supports it; an empty value keeps the provider default.
-- context_tokens and max_output_tokens are 0 when the panel should not impose
-- a limit. They are model-scoped because a cheap flash model and a long-context
-- model rarely share the same budget.

ALTER TABLE ai_providers ADD COLUMN thinking TEXT NOT NULL DEFAULT 'auto';
ALTER TABLE ai_providers ADD COLUMN reasoning_effort TEXT NOT NULL DEFAULT '';
ALTER TABLE ai_providers ADD COLUMN context_tokens INTEGER NOT NULL DEFAULT 0;
ALTER TABLE ai_providers ADD COLUMN max_output_tokens INTEGER NOT NULL DEFAULT 0;
