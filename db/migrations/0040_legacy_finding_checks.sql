-- Existing installations may already have the original finding_checks table.
-- 0036's CREATE TABLE IF NOT EXISTS preserves it without adding newer columns.
-- Never infer a historical source fingerprint from today's mutable finding:
-- an empty fingerprint means unknown, so FinishFindingCheck cannot apply a
-- pre-upgrade check against evidence it did not seal. Preserve all old rows,
-- snapshots, conclusions, timestamps and lifecycle states.
ALTER TABLE finding_checks
 ADD COLUMN IF NOT EXISTS source_fingerprint TEXT NOT NULL DEFAULT '',
 ADD COLUMN IF NOT EXISTS applied BOOLEAN NOT NULL DEFAULT false,
 ADD COLUMN IF NOT EXISTS apply_note TEXT NOT NULL DEFAULT '';

-- The original 0036 migration creates these on both old and new tables.
-- Keep this compatibility repair independently idempotent as well.
CREATE INDEX IF NOT EXISTS idx_finding_checks_history ON finding_checks(finding_id,id DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_finding_checks_active ON finding_checks(finding_id)
 WHERE status IN ('pending','running');
