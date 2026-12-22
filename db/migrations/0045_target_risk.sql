CREATE TABLE IF NOT EXISTS target_risk (
    id BIGSERIAL PRIMARY KEY,
    task_id BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    host TEXT NOT NULL,
    response_level INT NOT NULL DEFAULT 3 CHECK (response_level BETWEEN 1 AND 5),
    business_impact INT NOT NULL DEFAULT 3 CHECK (business_impact BETWEEN 1 AND 5),
    discovery_risk INT NOT NULL DEFAULT 20 CHECK (discovery_risk BETWEEN 0 AND 100),
    signals TEXT NOT NULL DEFAULT '',
    signal_count INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (task_id, host)
);
CREATE INDEX IF NOT EXISTS idx_target_risk_host ON target_risk(host);
