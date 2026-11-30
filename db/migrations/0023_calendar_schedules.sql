-- Calendar control is additive. Existing task admission, budgets and claims
-- continue to run through BaaRai's native task-control path.
CREATE TABLE IF NOT EXISTS task_schedules (
 id BIGSERIAL PRIMARY KEY,
 name TEXT NOT NULL CHECK(octet_length(name) BETWEEN 1 AND 240),
 remark TEXT NOT NULL DEFAULT '' CHECK(octet_length(remark)<=4000),
 enabled BOOLEAN NOT NULL DEFAULT false,
 timezone_mode TEXT NOT NULL DEFAULT 'beijing' CHECK(timezone_mode IN ('beijing','system')),
 schedule_type TEXT NOT NULL CHECK(schedule_type IN ('once','weekly')),
 run_date DATE, end_date DATE,
 weekdays JSONB NOT NULL DEFAULT '[]' CHECK(jsonb_typeof(weekdays)='array'),
 start_time TIME NOT NULL, end_time TIME,
 start_immediately BOOLEAN NOT NULL DEFAULT false,
 status TEXT NOT NULL DEFAULT 'waiting' CHECK(status IN ('waiting','running','outside','completed','error','paused')),
 last_window_key TEXT NOT NULL DEFAULT '',
 last_transition_at TIMESTAMPTZ, last_error TEXT NOT NULL DEFAULT '',
 version BIGINT NOT NULL DEFAULT 1,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(), updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 CHECK((schedule_type='once' AND run_date IS NOT NULL) OR (schedule_type='weekly' AND run_date IS NULL))
);
CREATE TABLE IF NOT EXISTS task_schedule_tasks (
 schedule_id BIGINT NOT NULL REFERENCES task_schedules(id) ON DELETE CASCADE,
 task_id BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 PRIMARY KEY(schedule_id,task_id)
);
CREATE INDEX IF NOT EXISTS task_schedule_task_index ON task_schedule_tasks(task_id);
CREATE TABLE IF NOT EXISTS task_schedule_history (
 id BIGSERIAL PRIMARY KEY,
 schedule_id BIGINT NOT NULL REFERENCES task_schedules(id) ON DELETE CASCADE,
 task_id BIGINT, action TEXT NOT NULL, success BOOLEAN NOT NULL,
 message TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS task_schedule_history_recent ON task_schedule_history(schedule_id,id DESC);
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS calendar_paused BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS calendar_manual_until TIMESTAMPTZ;
