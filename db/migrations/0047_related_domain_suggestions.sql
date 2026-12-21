CREATE TABLE IF NOT EXISTS related_domain_suggestions (
    id BIGSERIAL PRIMARY KEY,
    task_id BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    domain TEXT NOT NULL,
    signals JSONB NOT NULL DEFAULT '[]'::jsonb,
    source_fact_ids JSONB NOT NULL DEFAULT '[]'::jsonb,
    confidence INT NOT NULL DEFAULT 0 CHECK (confidence BETWEEN 0 AND 100),
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','auto_added','approved','dismissed')),
    reason TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    added_at TIMESTAMPTZ,
    UNIQUE(task_id,domain)
);
CREATE INDEX IF NOT EXISTS idx_related_domain_pending ON related_domain_suggestions(task_id,status,id);

ALTER TABLE findings ADD COLUMN IF NOT EXISTS source_fact_id BIGINT REFERENCES exploration_nodes(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_findings_source_fact ON findings(source_fact_id) WHERE source_fact_id IS NOT NULL;
