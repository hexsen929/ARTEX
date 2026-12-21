CREATE TABLE IF NOT EXISTS route_reviews (
    id BIGSERIAL PRIMARY KEY,
    task_id BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    source_fact_id BIGINT NOT NULL REFERENCES exploration_nodes(id) ON DELETE CASCADE,
    hypothesis_id BIGINT,
    route_key TEXT NOT NULL,
    executor_matrix JSONB NOT NULL,
    review_matrix JSONB NOT NULL DEFAULT '[]'::jsonb,
    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending','running','confirmed_exhausted','not_exhausted','unverified')),
    reviewer_conversation_id BIGINT REFERENCES conversations(id) ON DELETE SET NULL,
    review_summary TEXT NOT NULL DEFAULT '',
    review_evidence TEXT NOT NULL DEFAULT '',
    abnormal_count INT NOT NULL DEFAULT 0,
    dispatch_count INT NOT NULL DEFAULT 0,
    last_dispatched_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    reviewed_at TIMESTAMPTZ,
    UNIQUE(source_fact_id)
);
CREATE INDEX IF NOT EXISTS idx_route_reviews_task_status ON route_reviews(task_id,status,id);
CREATE INDEX IF NOT EXISTS idx_route_reviews_hypothesis ON route_reviews(task_id,hypothesis_id,status)
    WHERE hypothesis_id IS NOT NULL;

INSERT INTO agents(key,name,description,role,builtin,enabled,interactive_shell,run_seconds,max_turns)
VALUES ('recheck_arbiter','Route Recheck Arbiter','Independently challenges route exhaustion claims with changed identity, changed method, and at least three variants.','assistant',true,true,false,900,12)
ON CONFLICT(key) DO UPDATE SET name=EXCLUDED.name, description=EXCLUDED.description
WHERE agents.builtin;

UPDATE agents SET trigger_run_mode='serial',trigger_merge_mode='none',trigger_max_parallel=1
WHERE key='recheck_arbiter' AND builtin;
