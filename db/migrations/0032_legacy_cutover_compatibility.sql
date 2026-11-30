-- Existing 2.x installations can already own these extension tables. CREATE
-- TABLE IF NOT EXISTS does not add newer columns to those older definitions.
-- Keep all legacy rows and raw weekday text; never replace an extension table.
ALTER TABLE report_templates ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT now();
ALTER TABLE task_schedules ADD COLUMN IF NOT EXISTS version BIGINT NOT NULL DEFAULT 1;
DO $legacy_calendar$
BEGIN
 IF EXISTS (SELECT 1 FROM information_schema.columns
            WHERE table_schema=current_schema() AND table_name='task_schedules'
              AND column_name='weekdays' AND data_type='text') THEN
  ALTER TABLE task_schedules ADD COLUMN IF NOT EXISTS legacy_weekdays_text TEXT;
  UPDATE task_schedules SET legacy_weekdays_text=weekdays WHERE legacy_weekdays_text IS NULL;
  ALTER TABLE task_schedules DROP CONSTRAINT IF EXISTS task_schedules_check1;
  ALTER TABLE task_schedules ALTER COLUMN weekdays DROP DEFAULT;
  ALTER TABLE task_schedules ALTER COLUMN weekdays TYPE JSONB
    USING COALESCE(NULLIF(btrim(weekdays),''),'[]')::jsonb;
  ALTER TABLE task_schedules ALTER COLUMN weekdays SET DEFAULT '[]'::jsonb;
  ALTER TABLE task_schedules ADD CONSTRAINT task_schedules_weekdays_array
    CHECK(jsonb_typeof(weekdays)='array');
 END IF;
END
$legacy_calendar$;
DO $legacy_reviews$
BEGIN
 IF NOT EXISTS (SELECT 1 FROM information_schema.columns
                WHERE table_schema=current_schema() AND table_name='finding_case_review_runs'
                  AND column_name='source_fingerprints') THEN
  ALTER TABLE finding_case_review_runs ADD COLUMN IF NOT EXISTS legacy_state TEXT;
  UPDATE finding_case_review_runs SET legacy_state=state WHERE legacy_state IS NULL;
  -- A legacy active review has no revision seals. Preserve its selection and
  -- results, but require an explicit new review rather than inventing evidence.
  UPDATE finding_case_review_runs SET state='stopped',
    error=concat_ws('; ',NULLIF(error,''),'Legacy review retained; restart review to capture evidence revisions')
    WHERE state IN ('queued','running');
 END IF;
END
$legacy_reviews$;
ALTER TABLE finding_case_review_runs ADD COLUMN IF NOT EXISTS source_fingerprints JSONB NOT NULL DEFAULT '{}';
ALTER TABLE finding_case_review_runs ADD COLUMN IF NOT EXISTS created_at TIMESTAMPTZ NOT NULL DEFAULT now();
ALTER TABLE finding_case_review_runs ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT now();
