CREATE TABLE IF NOT EXISTS task_execution_policy (
 id BIGSERIAL PRIMARY KEY,
 task_id BIGINT NOT NULL UNIQUE REFERENCES tasks(id) ON DELETE CASCADE,
 exposure_mode TEXT NOT NULL DEFAULT 'inherit' CHECK(exposure_mode IN ('inherit','direct','prefer_proxy','require_proxy')),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE target_risk ADD COLUMN IF NOT EXISTS quiet_success_count INT NOT NULL DEFAULT 0;
