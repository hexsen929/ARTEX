-- A task may follow the process-wide egress profile (0) or select the
-- quiet, balanced, or aggressive profile (1..3) for platform-owned HTTP calls.
ALTER TABLE tasks
    ADD COLUMN IF NOT EXISTS ext_noise_level INTEGER NOT NULL DEFAULT 0;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid = 'tasks'::regclass
          AND conname = 'tasks_ext_noise_level_check'
    ) THEN
        ALTER TABLE tasks
            ADD CONSTRAINT tasks_ext_noise_level_check
            CHECK (ext_noise_level BETWEEN 0 AND 3);
    END IF;
END $$;
