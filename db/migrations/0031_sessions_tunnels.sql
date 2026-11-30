-- Managed foothold sessions and pivot tunnel ledgers. Secrets are encrypted by
-- db.SessionStore; these tables contain only ownership and lifecycle metadata.
CREATE TABLE IF NOT EXISTS sessions (
    id BIGSERIAL PRIMARY KEY,
    kind TEXT NOT NULL,
    host_asset_id BIGINT,
    url TEXT NOT NULL DEFAULT '',
    secret TEXT NOT NULL DEFAULT '',
    lang TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'alive' CHECK (status IN ('alive','dead')),
    created_by_task BIGINT,
    created_by_intent BIGINT,
    last_beat TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_sessions_status ON sessions(status);
CREATE INDEX IF NOT EXISTS idx_sessions_task ON sessions(created_by_task);
CREATE TABLE IF NOT EXISTS task_session_bindings (
    task_id BIGINT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    session_id BIGINT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (task_id, session_id)
);
CREATE INDEX IF NOT EXISTS idx_task_session_bindings_session ON task_session_bindings(session_id);
CREATE TABLE IF NOT EXISTS tunnels (
    id BIGSERIAL PRIMARY KEY,
    task_id BIGINT NOT NULL DEFAULT 0,
    kind TEXT NOT NULL CHECK (kind IN ('socks','portfwd')),
    adapter TEXT NOT NULL DEFAULT 'chisel',
    listen_host TEXT NOT NULL DEFAULT '',
    listen_port INT NOT NULL DEFAULT 0,
    target_host TEXT NOT NULL DEFAULT '',
    target_port INT NOT NULL DEFAULT 0,
    via_session_id BIGINT NOT NULL DEFAULT 0,
    remote_pid INT NOT NULL DEFAULT 0,
    deploy_params JSONB NOT NULL DEFAULT '{}',
    state TEXT NOT NULL DEFAULT 'deploying' CHECK (state IN ('deploying','alive','error','stopped')),
    last_check TIMESTAMPTZ NOT NULL DEFAULT now(),
    error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_tunnels_task ON tunnels(task_id);
CREATE INDEX IF NOT EXISTS idx_tunnels_state ON tunnels(state);
