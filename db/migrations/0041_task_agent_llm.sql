-- An absent role inherits Agent settings; 0 explicitly follows the task chain.
-- Positive values select a profile for this task only. Keep deleted profile IDs
-- visible so an unavailable explicit selection never silently changes models.
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS agent_llm_profiles JSONB NOT NULL DEFAULT '{}'
  CHECK (jsonb_typeof(agent_llm_profiles) = 'object');
