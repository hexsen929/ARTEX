CREATE OR REPLACE FUNCTION capture_goal_notification_event() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    owner_task BIGINT;
    proof_ids JSONB;
    goal_total BIGINT;
    goal_met BIGINT;
BEGIN
    IF NEW.kind <> 'goal' OR NEW.state <> 'met' OR OLD.state='met' THEN
        RETURN NEW;
    END IF;
    SELECT id INTO owner_task FROM tasks
      WHERE exploration_id=NEW.exploration_id AND deleted_at IS NULL;
    IF owner_task IS NULL THEN RETURN NEW; END IF;
    SELECT COUNT(*),COUNT(*) FILTER (WHERE state='met')
      INTO goal_total,goal_met FROM exploration_nodes
      WHERE exploration_id=NEW.exploration_id AND kind='goal';
    SELECT jsonb_agg(p.src_id ORDER BY p.src_id) INTO proof_ids FROM (
        SELECT DISTINCT e.src_id FROM exploration_edges e
          JOIN exploration_nodes src ON src.id=e.src_id AND src.exploration_id=NEW.exploration_id
         WHERE e.exploration_id=NEW.exploration_id AND e.dst_id=NEW.id
           AND e.rel='proves' AND src.kind IN ('fact','finding')
         ORDER BY e.src_id LIMIT 16
    ) p;
    IF proof_ids IS NULL THEN RETURN NEW; END IF;
    INSERT INTO notification_events(kind,finding_id,event_key,snapshot)
    VALUES ('goal_met',0,'goal-met:'||NEW.id::text||':'||NEW.content_version::text,
        jsonb_build_object('kind','goal_met','finding_id',0,'task_id',owner_task,
            'goal_id',NEW.id,'name',format('Task #%s: goal #%s achieved',owner_task,NEW.id),
            'evidence_ids',proof_ids,'goals_total',goal_total,'goals_met',goal_met))
    ON CONFLICT (event_key) WHERE event_key IS NOT NULL DO NOTHING;
    RETURN NEW;
EXCEPTION WHEN OTHERS THEN
    RAISE WARNING 'goal notification capture failed: goal %, SQLSTATE %', NEW.id, SQLSTATE;
    RETURN NEW;
END;
$$;
