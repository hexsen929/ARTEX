-- Recon suggestions are coverage proposals, never network target pins.
CREATE TABLE recon_scope_suggestions (
    id BIGSERIAL PRIMARY KEY,
    task_id BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    source_session_id BIGINT REFERENCES sessions(id) ON DELETE SET NULL,
    network CIDR NOT NULL,
    sample_ips JSONB NOT NULL DEFAULT '[]'::jsonb,
    hits BIGINT NOT NULL DEFAULT 1,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','dismissed')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_at TIMESTAMPTZ,
    decided_by TEXT NOT NULL DEFAULT '',
    decided_from TEXT NOT NULL DEFAULT '',
    UNIQUE(task_id, network)
);
CREATE INDEX idx_recon_scope_suggestions_pending ON recon_scope_suggestions(task_id, status, id);
