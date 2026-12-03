-- Operator-maintained evidence inventory, separate from task_credentials test
-- accounts. Username, secret and notes share the instance's encrypted payload.
CREATE TABLE IF NOT EXISTS credential_inventory (
    id BIGSERIAL PRIMARY KEY,
    task_id BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('password','hash','token','api_key','certificate','ssh_key','other')),
    domain TEXT NOT NULL DEFAULT '',
    secret TEXT NOT NULL CHECK (secret <> ''),
    username_present BOOLEAN NOT NULL DEFAULT false,
    note_present BOOLEAN NOT NULL DEFAULT false,
    source TEXT NOT NULL DEFAULT 'manual' CHECK (source IN ('manual','import')),
    source_task_id BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    source_host_asset_id BIGINT REFERENCES assets(id) ON DELETE SET NULL,
    source_intent_id BIGINT REFERENCES exploration_nodes(id) ON DELETE SET NULL,
    source_session_id BIGINT REFERENCES sessions(id) ON DELETE SET NULL,
    verified BOOLEAN NOT NULL DEFAULT false,
    verified_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT credential_inventory_local_source CHECK (source_task_id = task_id),
    CONSTRAINT credential_inventory_verification CHECK (verified = (verified_at IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS idx_credential_inventory_task ON credential_inventory(task_id, id DESC);
CREATE INDEX IF NOT EXISTS idx_credential_inventory_domain ON credential_inventory(task_id, domain);
CREATE INDEX IF NOT EXISTS idx_credential_inventory_asset ON credential_inventory(task_id, source_host_asset_id)
    WHERE source_host_asset_id IS NOT NULL;
