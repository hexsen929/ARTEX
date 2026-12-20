-- A confirmed fact can resolve the review hint it closes. Keep the timestamp
-- separate from updated_at, which also changes during ordinary graph edits.
ALTER TABLE exploration_nodes
    ADD COLUMN IF NOT EXISTS resolved_at TIMESTAMPTZ;

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conrelid='exploration_nodes'::regclass
          AND conname='ck_node_state'
          AND pg_get_constraintdef(oid) NOT LIKE '%resolved%'
    ) THEN
        ALTER TABLE exploration_nodes DROP CONSTRAINT ck_node_state;
        ALTER TABLE exploration_nodes ADD CONSTRAINT ck_node_state CHECK (
            (kind='begin'   AND state IN ('open')) OR
            (kind='intent'  AND state IN ('open','running','paused','done','blocked','exhausted','stopped','deleted')) OR
            (kind='goal'    AND state IN ('open','met','abandoned')) OR
            (kind='fact'    AND state IN ('confirmed','dismissed','origin')) OR
            (kind='finding' AND state IN ('confirmed','dismissed')) OR
            (kind='hint'    AND state IN ('active','consumed','resolved')) OR
            (kind='digest'  AND state IN ('active','superseded'))
        );
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_nodes_hint_state
    ON exploration_nodes(state) WHERE kind='hint';
