ALTER TABLE findings ADD COLUMN IF NOT EXISTS disposition_changed_at TIMESTAMPTZ NOT NULL DEFAULT now();
CREATE OR REPLACE FUNCTION stamp_finding_disposition() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.status IS DISTINCT FROM OLD.status OR NEW.verification_status IS DISTINCT FROM OLD.verification_status THEN
  NEW.disposition_changed_at=now();
 END IF;
 RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS trg_finding_disposition ON findings;
CREATE TRIGGER trg_finding_disposition BEFORE UPDATE ON findings FOR EACH ROW EXECUTE FUNCTION stamp_finding_disposition();
ALTER TABLE finding_checks DROP CONSTRAINT IF EXISTS finding_checks_kind_check;
ALTER TABLE finding_checks ADD CONSTRAINT finding_checks_kind_check CHECK(kind IN ('verify','retest','reopen_candidate'));
CREATE TABLE IF NOT EXISTS finding_reopen_events (
 id BIGSERIAL PRIMARY KEY,
 task_id BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 finding_id BIGINT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
 source_node_id BIGINT NOT NULL REFERENCES exploration_nodes(id) ON DELETE CASCADE,
 source_disposition_at TIMESTAMPTZ NOT NULL,
 check_id BIGINT REFERENCES finding_checks(id) ON DELETE SET NULL,
 dispatch_count INT NOT NULL DEFAULT 0,
 last_dispatched_at TIMESTAMPTZ,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 UNIQUE(finding_id,source_node_id)
);
CREATE INDEX IF NOT EXISTS idx_finding_reopen_pending ON finding_reopen_events(check_id,id);
