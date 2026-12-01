-- Lifecycle facts share the durable delivery outbox with findings. No historical
-- rows are backfilled: installing an update must not announce old completions.
ALTER TABLE notification_events ADD COLUMN IF NOT EXISTS event_key TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS uq_notification_events_event_key
    ON notification_events(event_key) WHERE event_key IS NOT NULL;

CREATE OR REPLACE FUNCTION capture_task_notification_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    goal_total BIGINT;
    goal_met BIGINT;
    finding_total BIGINT;
BEGIN
    IF NEW.deleted_at IS NOT NULL OR NEW.status NOT IN ('done','failed','timeout')
       OR OLD.status IN ('done','failed','timeout') THEN
        RETURN NEW;
    END IF;
    SELECT COUNT(*), COUNT(*) FILTER (WHERE state='met') INTO goal_total, goal_met
      FROM exploration_nodes WHERE exploration_id=NEW.exploration_id AND kind='goal';
    SELECT COUNT(*) INTO finding_total FROM findings WHERE task_id=NEW.id;
    -- Only identifiers and bounded numeric summaries leave this transaction.
    -- Task descriptions, goals, model transcripts and evidence are never copied.
    INSERT INTO notification_events(kind,finding_id,event_key,snapshot)
    VALUES ('task_completed',0,
        'task-completed:'||NEW.id::text||':'||EXTRACT(EPOCH FROM COALESCE(NEW.completed_at,statement_timestamp()))::text,
        jsonb_build_object('kind','task_completed','finding_id',0,'task_id',NEW.id,
            'task_status',NEW.status,'name',format('Task #%s finished',NEW.id),
            'goals_total',goal_total,'goals_met',goal_met,'findings_total',finding_total))
    ON CONFLICT (event_key) WHERE event_key IS NOT NULL DO NOTHING;
    RETURN NEW;
EXCEPTION WHEN OTHERS THEN
    -- A notification fault must not roll back the task's terminal transition.
    -- PL/pgSQL's exception block provides the same subtransaction isolation as
    -- the finding writer's savepoint. Do not log task text or SQL error values.
    RAISE WARNING 'task notification capture failed: task %, SQLSTATE %', NEW.id, SQLSTATE;
    RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS trg_task_notification_event ON tasks;
CREATE TRIGGER trg_task_notification_event AFTER UPDATE OF status ON tasks
    FOR EACH ROW WHEN (OLD.status IS DISTINCT FROM NEW.status)
    EXECUTE FUNCTION capture_task_notification_event();

CREATE OR REPLACE FUNCTION capture_goal_notification_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    owner_task BIGINT;
    proof_ids JSONB;
BEGIN
    IF NEW.kind <> 'goal' OR NEW.state <> 'met' OR OLD.state='met' THEN
        RETURN NEW;
    END IF;
    SELECT id INTO owner_task FROM tasks
      WHERE exploration_id=NEW.exploration_id AND deleted_at IS NULL;
    IF owner_task IS NULL THEN RETURN NEW; END IF;
    -- prove_goal validates evidence before writing its same-exploration proves
    -- edge and then changing state. A bare state edit without that edge is not
    -- a proven goal and must not generate a success notification. Retain only
    -- bounded reference IDs, never proof payloads, URLs or credentials.
    SELECT jsonb_agg(p.src_id ORDER BY p.src_id) INTO proof_ids FROM (
        SELECT DISTINCT e.src_id FROM exploration_edges e
          JOIN exploration_nodes src ON src.id=e.src_id AND src.exploration_id=NEW.exploration_id
         WHERE e.exploration_id=NEW.exploration_id AND e.dst_id=NEW.id
           AND e.rel='proves' AND src.kind IN ('fact','finding')
         ORDER BY e.src_id LIMIT 16
    ) p;
    IF proof_ids IS NULL THEN RETURN NEW; END IF;
    INSERT INTO notification_events(kind,finding_id,event_key,snapshot)
    VALUES ('goal_met',0,
        'goal-met:'||NEW.id::text||':'||NEW.content_version::text,
        jsonb_build_object('kind','goal_met','finding_id',0,'task_id',owner_task,
            'goal_id',NEW.id,'name',format('Task #%s: goal #%s achieved',owner_task,NEW.id),
            'evidence_ids',proof_ids))
    ON CONFLICT (event_key) WHERE event_key IS NOT NULL DO NOTHING;
    RETURN NEW;
EXCEPTION WHEN OTHERS THEN
    RAISE WARNING 'goal notification capture failed: goal %, SQLSTATE %', NEW.id, SQLSTATE;
    RETURN NEW;
END;
$$;
DROP TRIGGER IF EXISTS trg_goal_notification_event ON exploration_nodes;
CREATE TRIGGER trg_goal_notification_event AFTER UPDATE OF state ON exploration_nodes
    FOR EACH ROW WHEN (OLD.state IS DISTINCT FROM NEW.state AND NEW.kind='goal' AND NEW.state='met')
    EXECUTE FUNCTION capture_goal_notification_event();
