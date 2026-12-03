-- Independent verification history; existing retests and human disposition
-- remain separate. Snapshots are immutable once the check is created.
CREATE TABLE IF NOT EXISTS finding_checks (
 id BIGSERIAL PRIMARY KEY,
 finding_id BIGINT NOT NULL REFERENCES findings(id) ON DELETE CASCADE,
 kind TEXT NOT NULL CHECK(kind IN ('verify','retest')),
 conversation_id BIGINT UNIQUE REFERENCES conversations(id) ON DELETE SET NULL,
 status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending','running','completed','failed','stopped')),
 verdict TEXT NOT NULL DEFAULT '' CHECK(verdict IN ('','verified','false_positive','inconclusive')),
 snapshot JSONB NOT NULL,
 source_fingerprint TEXT NOT NULL,
 summary TEXT NOT NULL DEFAULT '',
 evidence TEXT NOT NULL DEFAULT '',
 error TEXT NOT NULL DEFAULT '',
 applied BOOLEAN NOT NULL DEFAULT false,
 apply_note TEXT NOT NULL DEFAULT '',
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 started_at TIMESTAMPTZ,
 finished_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_finding_checks_history ON finding_checks(finding_id,id DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_finding_checks_active ON finding_checks(finding_id)
 WHERE status IN ('pending','running');

CREATE OR REPLACE FUNCTION stop_deleted_conversation_check() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 UPDATE finding_checks SET status='stopped',error='verification session deleted',finished_at=now()
 WHERE conversation_id=OLD.id AND status IN ('pending','running');
 RETURN OLD;
END;
$$;
DROP TRIGGER IF EXISTS trg_conversation_check_delete ON conversations;
CREATE TRIGGER trg_conversation_check_delete BEFORE DELETE ON conversations
 FOR EACH ROW EXECUTE FUNCTION stop_deleted_conversation_check();
