-- Keep the task identity after deletion so a bound conversation cannot become global.
CREATE TABLE IF NOT EXISTS remote_conversations (
 conversation_id BIGINT PRIMARY KEY REFERENCES conversations(id) ON DELETE CASCADE,
 task_id BIGINT,
 agent_key TEXT NOT NULL,
 kind TEXT NOT NULL CHECK (kind IN ('c2','vps','webshell')),
 resource_revision BIGINT NOT NULL DEFAULT 0,
 resource_id BIGINT NOT NULL
);
CREATE INDEX IF NOT EXISTS remote_conversation_task ON remote_conversations(task_id);
ALTER TABLE c2_tasks ADD COLUMN IF NOT EXISTS owner_task_id BIGINT REFERENCES tasks(id) ON DELETE CASCADE;
